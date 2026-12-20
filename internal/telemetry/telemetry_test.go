package telemetry

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus/promhttp"
)

func TestHTTPPropagatesRequestIDAndRecordsRoute(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /movie/{id}", func(w http.ResponseWriter, r *http.Request) {
		if r.Context().Value(requestIDKey{}) != "movie-42" {
			t.Fatal("request ID missing from context")
		}
		w.WriteHeader(http.StatusNotFound)
	})
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/movie/42", nil)
	req.Header.Set(RequestIDHeader, "movie-42")
	HTTP(mux).ServeHTTP(w, req)
	if w.Code != 404 || w.Header().Get(RequestIDHeader) != "movie-42" {
		t.Fatalf("status=%d headers=%v", w.Code, w.Header())
	}
	metrics := httptest.NewRecorder()
	promhttp.Handler().ServeHTTP(metrics, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if !strings.Contains(metrics.Body.String(), `catalog_requests_total{code="404",protocol="http",route="/movie/{id}"} 1`) {
		t.Fatal("request metric with route template missing")
	}
}

func TestInvalidRequestIDIsReplaced(t *testing.T) {
	_, id := withRequestID(context.Background(), "spaces are invalid")
	if len(id) != 32 {
		t.Fatalf("invalid generated request ID %q", id)
	}
}
