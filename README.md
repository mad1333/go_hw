# HW 9

## Запуск

Нужны Go 1.26+, PostgreSQL и Redis. Из каталога Go-модуля:

```sh
docker run -d --name go-hw-postgres -e POSTGRES_USER=movies -e POSTGRES_PASSWORD=movies -e POSTGRES_DB=movies -p 5432:5432 postgres:17
docker run -d --name go-hw-redis -p 6379:6379 redis:7
export DATABASE_URL='postgres://movies:movies@localhost:5432/movies?sslmode=disable'
export REDIS_ADDR='localhost:6379'
go run ./cmd/movie-service
```

При старте приложение автоматически применяет SQL-миграции из `internal/adapter/postgres/migrations`, синхронизирует отсутствующие фильмы со стендом и строит индекс по всем фильмам PostgreSQL. HTTP и gRPC запускаются после завершения этих действий. Повторная загрузка не создаёт дубликаты.

## Переменные окружения

| Переменная | Назначение | Значение по умолчанию |
| --- | --- | --- |
| `MOVIE_BASE_URL` | URL фильм-стенда | `https://homeworksite.site` |
| `HTTP_ADDR` | Адрес HTTP | `:8080` |
| `GRPC_ADDR` | Адрес gRPC | `:9090` |
| `DATABASE_URL` | DSN PostgreSQL | Обязательная |
| `REDIS_ADDR` | Адрес Redis без пароля | `localhost:6379` |

## Поиск и кэш

Индекс Redis: `go_hw:index:<слово>` — Set идентификаторов фильмов без TTL. Слова выделяются как последовательности Unicode-букв и цифр из `title` и `director` и приводятся к нижнему регистру.

Многословный поиск использует AND: Redis `SINTER` находит фильмы, содержащие все слова запроса в названии или имени режиссёра. Поиск идёт по целым словам. Фильмы по найденным идентификаторам читаются из PostgreSQL одним запросом.

Ключ ответа: `go_hw:cache:<SHA-256 запроса после удаления крайних пробелов>`. Значение — полный JSON-массив фильмов, TTL — 3600 секунд с момента записи. Чтение не продлевает TTL. Повторный запрос возвращает ответ из Redis без обращения к PostgreSQL. Пустой результат тоже кэшируется; ошибки не кэшируются.

При каждом старте индекс заменяется и старый кэш ответов удаляется. После очистки Redis следующий запуск восстановит индекс из PostgreSQL, включая ранее загруженные фильмы. Приложению нужен отдельный Redis либо выделенные префиксы `go_hw:index:` и `go_hw:cache:`.

## Запросы

```sh
curl --get --data-urlencode 'q=Solaris' http://localhost:8080/search
curl --get --data-urlencode 'q=Andrei Tarkovsky' http://localhost:8080/search
curl --get --data-urlencode 'q=SOLARIS' http://localhost:8080/search
curl 'http://localhost:8080/load-movies?from=1&to=3'
curl http://localhost:8080/last-movie
```

Пустой запрос — HTTP 400. Успешный поиск — HTTP 200 и массив `id`, `title`, `year`, `director`; без совпадений — `[]`. Ошибка хранилища — HTTP 500.

Swagger: `http://localhost:8080/swagger/index.html`. gRPC сохраняет методы `LoadMovies` и `GetLastMovie` из `api/movies/v1/movies.proto`.

## Тесты

```sh
go test -race ./...
TEST_DATABASE_URL="$DATABASE_URL" TEST_REDIS_ADDR="$REDIS_ADDR" go test -race -p 1 ./...
```

Для интеграционных тестов используйте отдельный тестовый PostgreSQL и Redis: тесты создают временные схемы и перестраивают поисковый индекс.

## Docker Compose

```sh
docker compose up --build
docker compose down
```

API: http://localhost:8080. Задайте `MOVIE_BASE_URL` в окружении перед запуском для выбора стенда. `CATALOG_PORT` и `CATALOG_GRPC_PORT` задают опубликованные порты, по умолчанию 8080 и 9090. Compose передаёт приложению `HTTP_ADDR`, `DATABASE_URL` и `REDIS_ADDR`, используя внутренние имена сервисов для PostgreSQL и Redis. Данные PostgreSQL сохраняются в томе между запусками.

## Локальный Kubernetes

```sh
kind create cluster --name go-hw
docker build -t go-hw-catalog:local .
kind load docker-image go-hw-catalog:local --name go-hw
kubectl apply --context kind-go-hw -f k8s/
kubectl --context kind-go-hw rollout status deployment/catalog-service --timeout=10m
kubectl --context kind-go-hw get deployment catalog-service
kubectl --context kind-go-hw port-forward service/catalog-service 8080:8080
```

При `READY 2/2` запрос в другом терминале возвращает HTTP 200 и фильм из каталога.

```sh
curl -f http://localhost:8080/last-movie
kubectl --context kind-go-hw scale deployment/catalog-service --replicas=3
```

Адреса сервисов задаются в `catalog-config`, DSN и пароль в `catalog-secret`. Значения в Secret предназначены для локального запуска. Для остановки удалите ресурсы командой `kubectl --context kind-go-hw delete -f k8s/`. Команда `kind delete cluster --name go-hw` удаляет локальный кластер вместе с данными.

## Веб-поиск

Откройте http://localhost:8080, введите название фильма или имя режиссёра и нажмите «Найти». Результаты открываются на странице `/results`. [Видео работы поиска](docs/search-demo.webm).

Миграция `002_movie_details.sql` добавляет необязательные поля `genre`, `duration_minutes`, `wikidata_id`, `poster_image_url` и `ratings`. При старте дополнительные поля обновляются и у ранее сохранённых фильмов. Записи без этих полей остаются доступны через поиск.

Покрытие проверяется командой:

```sh
go test -coverpkg=./... -coverprofile=coverage.out ./...
go tool cover -func=coverage.out
```

## Мониторинг

Стек ДЗ 9 запускается той же командой `docker compose up --build`.

| Сервис | Адрес по умолчанию |
| --- | --- |
| Метрики каталога | http://localhost:8080/metrics |
| Prometheus | http://localhost:9091 |
| Grafana | http://localhost:3000 |

Для локальной Grafana используется вход `admin` / `admin`. Порты можно переопределить через `PROMETHEUS_PORT` и `GRAFANA_PORT`. В папке **Catalog** автоматически появляются шесть дашбордов, а в **Explore** доступны Prometheus и Loki.

Пример запроса с собственным идентификатором:

```sh
curl -i -H 'X-Request-ID: search-demo' 'http://localhost:8080/search?q=Solaris'
curl 'http://localhost:8080/search?q=missing'
curl 'http://localhost:8080/load-movies?from=1&to=2'
```

Каталог возвращает `X-Request-ID` в HTTP-ответе и `x-request-id` в метаданных gRPC. Если идентификатор отсутствует, каталог генерирует его. В Explore выберите Loki и выполните:

```logql
{service="catalog-service"} | json | request_id="search-demo"
```

Alloy читает stdout контейнера каталога через Docker socket. Loki индексирует метки сервиса и Compose-проекта. Текст поиска, идентификатор запроса и название фильма доступны в JSON-логах. Prometheus собирает метрики каждые пять секунд. Для графиков частоты запросов и задержки нужно дождаться нескольких сборов.
