package httpapi

import (
	"context"
	"html/template"
	"net/http"
	"strings"
	"time"

	"go_hw/internal/domain"
	"go_hw/internal/usecase"
)

const page = `<!doctype html>
<html lang="ru"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Поиск фильмов</title>
<style>
body{margin:0;background:#f4f3ef;color:#242321;font:16px/1.5 system-ui,sans-serif}
main{max-width:740px;margin:12vh auto;padding:0 24px}h1{font-size:clamp(2rem,7vw,3.8rem);line-height:1.05}
form{display:flex;flex-wrap:wrap;gap:12px}input,button{font:inherit;padding:12px 16px;border:1px solid #625e54;border-radius:6px}
input{flex:1;min-width:180px}button{background:#242321;color:white;cursor:pointer}
ul{list-style:none;padding:0}li{display:flex;gap:16px;border-top:1px solid #c7c3ba;padding:14px 0}
li img{width:72px;height:104px;object-fit:cover}h3{margin:0}
</style></head>
<body><main><h1>Поиск фильмов</h1>
<form action="/results" method="GET"><input name="q" aria-label="Название или режиссёр" placeholder="Название или режиссёр" value="{{.Query}}" required><button>Найти</button></form>
{{if .Show}}<h2>Результаты поиска</h2>
{{if .Error}}<p>{{.Error}}</p>{{else}}<ul>{{range .Movies}}<li>
{{with .PosterImageURL}}<img src="{{.}}" alt="" loading="lazy">{{end}}
<div><h3>{{.Title}}</h3>{{.Year}} · {{.Director}}{{with .Genre}} · {{.}}{{end}}{{with .DurationMinutes}} · {{.}} мин{{end}}{{with .Ratings}} · {{.}}{{end}}</div>
</li>{{else}}<li>Фильмы не найдены.</li>{{end}}</ul>{{end}}{{end}}
</main></body></html>`

var searchPage = template.Must(template.New("search").Parse(page))

type pageData struct {
	Query  string
	Show   bool
	Error  string
	Movies []domain.Movie
}

func registerWeb(mux *http.ServeMux, search usecase.MovieSearch) {
	render := func(w http.ResponseWriter, status int, data pageData) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
		searchPage.Execute(w, data)
	}
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		render(w, http.StatusOK, pageData{})
	})
	mux.HandleFunc("GET /results", func(w http.ResponseWriter, r *http.Request) {
		query := strings.TrimSpace(r.URL.Query().Get("q"))
		data := pageData{Query: query, Show: true}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		movies, err := search.Search(ctx, query)
		switch {
		case domain.Code(err) == "invalid_argument":
			data.Error = "Введите название фильма или имя режиссёра."
			render(w, http.StatusBadRequest, data)
		case err != nil:
			data.Error = "Не удалось выполнить поиск."
			render(w, http.StatusInternalServerError, data)
		default:
			data.Movies = movies
			render(w, http.StatusOK, data)
		}
	})
}
