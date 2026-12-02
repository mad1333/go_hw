package httpapi

import (
	"context"
	"errors"
	"go_hw/internal/domain"
	"net/http/httptest"
	"strings"
	"testing"
)

type searchFunc func(context.Context, string) ([]domain.Movie, error)

func (f searchFunc) Search(ctx context.Context, q string) ([]domain.Movie, error) { return f(ctx, q) }
func TestSearchResponses(t *testing.T) {
	tests := []struct {
		path   string
		result []domain.Movie
		err    error
		status int
	}{
		{"/search?q=Solaris", []domain.Movie{{ID: 1, Title: "Solaris", Year: 1972, Director: "Andrei Tarkovsky"}}, nil, 200},
		{"/search?q=missing", []domain.Movie{}, nil, 200},
		{"/search", nil, &domain.Error{Code: "invalid_argument", Message: "q must not be empty"}, 400},
		{"/search?q=Solaris", nil, errors.New("database unavailable"), 500},
	}
	for _, tt := range tests {
		handler := New(nil, searchFunc(func(context.Context, string) ([]domain.Movie, error) { return tt.result, tt.err }))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", tt.path, nil))
		if w.Code != tt.status {
			t.Fatalf("%s: %d %s", tt.path, w.Code, w.Body.String())
		}
		if tt.status == 200 && len(tt.result) == 0 && w.Body.String() != "[]\n" {
			t.Fatal(w.Body.String())
		}
		if tt.status >= 400 && w.Body.Len() == 0 {
			t.Fatal("empty error")
		}
	}
}

func TestSearchPages(t *testing.T) {
	handler := New(nil, searchFunc(func(_ context.Context, q string) ([]domain.Movie, error) {
		switch q {
		case "Tarkovsky":
			return []domain.Movie{{ID: 1, Title: "Solaris <script>", Director: q, Year: 1972}}, nil
		case "":
			return nil, &domain.Error{Code: "invalid_argument", Message: "missing q"}
		case "error":
			return nil, errors.New("backend offline")
		default:
			return nil, nil
		}
	}))
	for _, tt := range []struct {
		path   string
		status int
		body   string
	}{
		{"/", 200, `action="/results" method="GET"`},
		{"/results?q=Tarkovsky", 200, "Solaris &lt;script&gt;"},
		{"/results?q=unknown", 200, "Фильмы не найдены."},
		{"/results", 400, "Введите название"},
		{"/results?q=error", 500, "Не удалось"},
	} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", tt.path, nil))
		if w.Code != tt.status || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") || !strings.Contains(w.Body.String(), tt.body) {
			t.Fatalf("%s: %d %s", tt.path, w.Code, w.Body.String())
		}
	}
}
