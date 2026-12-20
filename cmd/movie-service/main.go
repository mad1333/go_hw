package main

import (
	"context"
	"errors"
	"fmt"
	pb "go_hw/api/movies/v1"
	"go_hw/internal/adapter/moviehttp"
	"go_hw/internal/adapter/postgres"
	redisstore "go_hw/internal/adapter/redis"
	"go_hw/internal/config"
	"go_hw/internal/handler/grpcapi"
	"go_hw/internal/handler/httpapi"
	"go_hw/internal/telemetry"
	"go_hw/internal/usecase"
	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func serve(ctx context.Context) error {
	c, err := config.Load()
	if err != nil {
		return err
	}
	if c.DatabaseURL == "" {
		return fmt.Errorf("DATABASE_URL must not be empty")
	}
	startup, cancelStartup := context.WithTimeout(ctx, 10*time.Minute)
	defer cancelStartup()
	repository, err := postgres.New(startup, c.DatabaseURL)
	if err != nil {
		return err
	}
	defer repository.Close()
	if err = repository.Migrate(startup); err != nil {
		return fmt.Errorf("migrate database: %w", err)
	}
	client := &http.Client{}
	defer client.CloseIdleConnections()
	provider := moviehttp.New(c.BaseURL, client, 5*time.Second)
	store, err := redisstore.New(startup, c.RedisAddr)
	if err != nil {
		return err
	}
	defer store.Close()
	search := usecase.NewSearch(repository, store, store)
	err = repository.WithStartupLock(startup, func() error {
		if err := usecase.NewSynchronizer(provider, repository).Sync(startup); err != nil {
			return fmt.Errorf("synchronize movies: %w", err)
		}
		if err := search.BuildIndex(startup); err != nil {
			return fmt.Errorf("build search index: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	cancelStartup()
	service := usecase.NewStored(repository)
	httpListener, err := net.Listen("tcp", c.HTTPAddr)
	if err != nil {
		return fmt.Errorf("HTTP listen: %w", err)
	}
	defer httpListener.Close()
	grpcListener, err := net.Listen("tcp", c.GRPCAddr)
	if err != nil {
		return fmt.Errorf("gRPC listen: %w", err)
	}
	defer grpcListener.Close()

	httpServer := &http.Server{Handler: telemetry.HTTP(httpapi.New(service, search)), ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 35 * time.Second, IdleTimeout: 60 * time.Second, BaseContext: func(net.Listener) context.Context { return ctx }}
	grpcServer := grpc.NewServer(grpc.UnaryInterceptor(telemetry.GRPC), grpc.StreamInterceptor(telemetry.GRPCStream))
	pb.RegisterMovieServiceServer(grpcServer, grpcapi.New(service))
	reflection.Register(grpcServer)
	probes, stopProbes := context.WithCancel(ctx)
	probeDone := make(chan struct{})
	defer func() { stopProbes(); <-probeDone }()
	go func() {
		defer close(probeDone)
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for probes.Err() == nil {
			telemetry.CheckDependency(probes, "postgres", repository.Ping)
			telemetry.CheckDependency(probes, "redis", store.Ping)
			select {
			case <-probes.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	errs := make(chan error, 2)
	go func() { errs <- httpServer.Serve(httpListener) }()
	go func() { errs <- grpcServer.Serve(grpcListener) }()
	slog.Info("catalog listening", "http", httpListener.Addr().String(), "grpc", grpcListener.Addr().String())
	select {
	case <-ctx.Done():
	case err = <-errs:
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() { grpcServer.GracefulStop(); close(done) }()
	if e := httpServer.Shutdown(shutdown); e != nil {
		httpServer.Close()
	}
	select {
	case <-done:
	case <-shutdown.Done():
		grpcServer.Stop()
	}
	if errors.Is(err, http.ErrServerClosed) || errors.Is(err, grpc.ErrServerStopped) {
		return nil
	}
	return err
}
func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := serve(ctx)
	stop()
	if err != nil {
		slog.Error("catalog stopped", "error", err)
		os.Exit(1)
	}
}
