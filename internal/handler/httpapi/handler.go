package httpapi

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	swaggerfiles "github.com/swaggo/files/v2"
	"go_hw/internal/domain"
	"go_hw/internal/usecase"
	"net/http"
	"strconv"
	"time"
)

//go:embed openapi.json
var spec []byte

const index = `<!doctype html><html><head><meta charset="utf-8"><title>Movies API</title><link rel="stylesheet" href="/swagger/assets/swagger-ui.css"></head><body><div id="swagger-ui"></div><script src="/swagger/assets/swagger-ui-bundle.js"></script><script>SwaggerUIBundle({url:"/swagger/openapi.json",dom_id:"#swagger-ui"});</script></body></html>`

func New(s usecase.MovieUseCase, search usecase.MovieSearch) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.Handler())
	if search != nil {
		registerWeb(mux, search)
	}
	mux.HandleFunc("GET /search", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		if search == nil {
			write(w, 500, map[string]string{"error": "search is unavailable"})
			return
		}
		movies, err := search.Search(ctx, r.URL.Query().Get("q"))
		if err != nil {
			if domain.Code(err) == "invalid_argument" {
				write(w, 400, map[string]string{"error": err.Error()})
			} else {
				write(w, 500, map[string]string{"error": "search failed"})
			}
			return
		}
		write(w, 200, movies)
	})
	mux.HandleFunc("GET /load-movies", func(w http.ResponseWriter, r *http.Request) {
		from, e1 := strconv.Atoi(r.URL.Query().Get("from"))
		to, e2 := strconv.Atoi(r.URL.Query().Get("to"))
		if e1 != nil || e2 != nil || len(r.URL.Query()["from"]) != 1 || len(r.URL.Query()["to"]) != 1 {
			write(w, 400, map[string]string{"error": "from and to must each be a single integer"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		movies, err := s.LoadMovies(ctx, from, to)
		var partial *domain.PartialError
		if errors.As(err, &partial) {
			code := http.StatusMultiStatus
			if len(movies) == 0 {
				code = http.StatusBadGateway
			}
			write(w, code, domain.Batch{Movies: movies, Errors: partial.Failures})
			return
		}
		if err != nil {
			writeError(w, err)
			return
		}
		write(w, 200, movies)
	})
	mux.HandleFunc("GET /last-movie", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		m, err := s.GetLastMovie(ctx)
		if err != nil {
			writeError(w, err)
			return
		}
		write(w, 200, m)
	})
	mux.HandleFunc("GET /swagger/index.html", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(index))
	})
	mux.HandleFunc("GET /swagger/openapi.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(spec)
	})
	mux.Handle("GET /swagger/assets/", http.StripPrefix("/swagger/assets/", http.FileServer(http.FS(swaggerfiles.FS))))
	return mux
}
func write(w http.ResponseWriter, code int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(value)
}
func writeError(w http.ResponseWriter, err error) {
	code := http.StatusBadGateway
	switch domain.Code(err) {
	case "invalid_argument":
		code = 400
	case "not_found":
		code = 404
	case "rate_limited":
		code = 503
	case "timeout":
		code = 504
	case "canceled":
		code = 408
	}
	write(w, code, map[string]string{"error": err.Error()})
}
