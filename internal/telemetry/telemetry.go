package telemetry

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"go_hw/internal/domain"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const RequestIDHeader = "X-Request-ID"

type requestIDKey struct{}

var (
	requests       = promauto.NewCounterVec(prometheus.CounterOpts{Name: "catalog_requests_total", Help: "Completed API requests."}, []string{"protocol", "route", "code"})
	requestTime    = promauto.NewHistogramVec(prometheus.HistogramOpts{Name: "catalog_request_duration_seconds", Help: "API request latency."}, []string{"protocol", "route"})
	dependencies   = promauto.NewCounterVec(prometheus.CounterOpts{Name: "catalog_dependency_requests_total", Help: "Completed dependency calls."}, []string{"dependency", "operation", "outcome"})
	dependencyTime = promauto.NewHistogramVec(prometheus.HistogramOpts{Name: "catalog_dependency_duration_seconds", Help: "Dependency call latency."}, []string{"dependency", "operation"})
	dependencyUp   = promauto.NewGaugeVec(prometheus.GaugeOpts{Name: "catalog_dependency_up", Help: "Result of the latest dependency health probe."}, []string{"dependency"})
	searches       = promauto.NewCounterVec(prometheus.CounterOpts{Name: "catalog_searches_total", Help: "Searches by result."}, []string{"outcome"})
	downloads      = promauto.NewCounterVec(prometheus.CounterOpts{Name: "catalog_movie_loads_total", Help: "Movie synchronization events."}, []string{"outcome"})
	catalogSize    = promauto.NewGauge(prometheus.GaugeOpts{Name: "catalog_movies", Help: "Movies in the database at the last successful synchronization."})
	catalogYears   = promauto.NewGaugeVec(prometheus.GaugeOpts{Name: "catalog_movies_by_year", Help: "Movies in the database by release year."}, []string{"year"})
	lastLoadTime   = promauto.NewGauge(prometheus.GaugeOpts{Name: "catalog_last_movie_load_timestamp_seconds", Help: "Unix timestamp of the last successful movie load."})
	syncDuration   = promauto.NewGauge(prometheus.GaugeOpts{Name: "catalog_sync_duration_seconds", Help: "Duration of the latest catalog synchronization."})
	syncSpeed      = promauto.NewGauge(prometheus.GaugeOpts{Name: "catalog_sync_movies_per_second", Help: "Movies saved per second during the latest synchronization."})
)

func init() {
	for _, outcome := range []string{"found", "empty", "error", "invalid"} {
		searches.WithLabelValues(outcome)
	}
	for _, outcome := range []string{"success", "error"} {
		downloads.WithLabelValues(outcome)
	}
}

func withRequestID(ctx context.Context, id string) (context.Context, string) {
	if len(id) == 0 || len(id) > 128 || strings.ContainsFunc(id, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.')
	}) {
		var bytes [16]byte
		rand.Read(bytes[:])
		id = hex.EncodeToString(bytes[:])
	}
	return context.WithValue(ctx, requestIDKey{}, id), id
}

func logEvent(ctx context.Context, level slog.Level, event string, attrs ...any) {
	if id, ok := ctx.Value(requestIDKey{}).(string); ok {
		attrs = append(attrs, "request_id", id)
	}
	slog.Log(ctx, level, event, attrs...)
}

func Dependency(ctx context.Context, name, operation string, err *error) func() {
	start := time.Now()
	return func() {
		outcome := "success"
		level := slog.LevelInfo
		if *err != nil {
			if domain.Code(*err) == "not_found" {
				outcome = "not_found"
			} else {
				outcome = "error"
				level = slog.LevelError
			}
		}
		duration := time.Since(start)
		dependencies.WithLabelValues(name, operation, outcome).Inc()
		dependencyTime.WithLabelValues(name, operation).Observe(duration.Seconds())
		logEvent(ctx, level, "dependency", "event", "dependency", "dependency", name, "operation", operation, "outcome", outcome, "duration_ms", duration.Milliseconds(), "error", *err)
	}
}

func CheckDependency(ctx context.Context, name string, ping func(context.Context) error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var err error
	defer Dependency(ctx, name, "ping", &err)()
	err = ping(ctx)
	up := 0.0
	if err == nil {
		up = 1
	}
	dependencyUp.WithLabelValues(name).Set(up)
}

func Search(ctx context.Context, query string, movies []domain.Movie, err error) {
	outcome := "found"
	level := slog.LevelInfo
	switch {
	case domain.Code(err) == "invalid_argument":
		outcome = "invalid"
	case err != nil:
		outcome = "error"
		level = slog.LevelError
	case len(movies) == 0:
		outcome = "empty"
	}
	searches.WithLabelValues(outcome).Inc()
	logEvent(ctx, level, "movie search", "event", "search", "query", query, "outcome", outcome, "results", len(movies), "error", err)
}

func MovieLoad(ctx context.Context, movie domain.Movie, err error) {
	outcome := "success"
	level := slog.LevelInfo
	if err != nil {
		outcome = "error"
		level = slog.LevelError
	} else {
		lastLoadTime.SetToCurrentTime()
	}
	downloads.WithLabelValues(outcome).Inc()
	logEvent(ctx, level, "movie load", "event", "movie_load", "outcome", outcome, "movie_id", movie.ID, "title", movie.Title, "error", err)
}

func Catalog(movies []domain.Movie) {
	catalogSize.Set(float64(len(movies)))
	years := make(map[int32]int)
	for _, movie := range movies {
		years[movie.Year]++
	}
	catalogYears.Reset()
	for year, count := range years {
		catalogYears.WithLabelValues(strconv.Itoa(int(year))).Set(float64(count))
	}
}

type response struct {
	http.ResponseWriter
	code int
}

func (r *response) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func (r *response) WriteHeader(code int) {
	if code >= 200 && r.code == 0 {
		r.code = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *response) Write(p []byte) (int, error) {
	if r.code == 0 {
		r.WriteHeader(http.StatusOK)
	}
	return r.ResponseWriter.Write(p)
}

func HTTP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, id := withRequestID(r.Context(), r.Header.Get(RequestIDHeader))
		w.Header().Set(RequestIDHeader, id)
		r = r.WithContext(ctx)
		start := time.Now()
		out := &response{ResponseWriter: w}
		next.ServeHTTP(out, r)
		_, route, matched := strings.Cut(r.Pattern, " ")
		if !matched {
			route = "unmatched"
		}
		if out.code == 0 {
			out.code = http.StatusOK
		}
		if route != "/metrics" {
			recordRequest(ctx, "http", route, strconv.Itoa(out.code), start, out.code >= 400, nil)
		}
	})
}

func recordRequest(ctx context.Context, protocol, route, code string, start time.Time, failed bool, err error) {
	duration := time.Since(start)
	requests.WithLabelValues(protocol, route, code).Inc()
	requestTime.WithLabelValues(protocol, route).Observe(duration.Seconds())
	level := slog.LevelInfo
	if failed {
		level = slog.LevelError
	}
	logEvent(ctx, level, "request completed", "event", "request", "protocol", protocol, "route", route, "code", code, "duration_ms", duration.Milliseconds(), "error", err)
}

func GRPC(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	start := time.Now()
	ctx, id := grpcContext(ctx)
	if err := grpc.SetHeader(ctx, metadata.Pairs(strings.ToLower(RequestIDHeader), id)); err != nil {
		return nil, err
	}
	reply, err := handler(ctx, req)
	code := status.Code(err)
	recordRequest(ctx, "grpc", info.FullMethod, code.String(), start, code != codes.OK, err)
	return reply, err
}

func SyncFinished(ctx context.Context, start time.Time, saved int, err error) {
	duration := time.Since(start)
	syncDuration.Set(duration.Seconds())
	syncSpeed.Set(float64(saved) / duration.Seconds())
	level := slog.LevelInfo
	if err != nil {
		level = slog.LevelError
	}
	logEvent(ctx, level, "catalog synchronization", "event", "sync", "saved", saved, "duration_ms", duration.Milliseconds(), "error", err)
}

type streamContext struct {
	grpc.ServerStream
	ctx context.Context
}

func (s streamContext) Context() context.Context { return s.ctx }

func GRPCStream(service any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
	start := time.Now()
	ctx, id := grpcContext(stream.Context())
	if err := stream.SetHeader(metadata.Pairs(strings.ToLower(RequestIDHeader), id)); err != nil {
		return err
	}
	err := handler(service, streamContext{ServerStream: stream, ctx: ctx})
	code := status.Code(err)
	recordRequest(ctx, "grpc", info.FullMethod, code.String(), start, code != codes.OK, err)
	return err
}

func grpcContext(ctx context.Context) (context.Context, string) {
	var incoming string
	if ids := metadata.ValueFromIncomingContext(ctx, strings.ToLower(RequestIDHeader)); len(ids) > 0 {
		incoming = ids[0]
	}
	return withRequestID(ctx, incoming)
}
