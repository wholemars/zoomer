package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	osSignal "os/signal"
	"syscall"
	"time"

	"github.com/zoomer/zoomer/internal/config"
	"github.com/zoomer/zoomer/internal/httpapi"
	"github.com/zoomer/zoomer/internal/meeting"
	signalhub "github.com/zoomer/zoomer/internal/signal"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	cfg, err := config.Load()
	if err != nil {
		logger.Error("configuration error", "error", err)
		os.Exit(1)
	}

	store, err := meeting.NewRedisStore(cfg.RedisAddr, cfg.RedisPassword, cfg.RedisDB, cfg.MeetingTTL)
	if err != nil {
		logger.Error("redis initialization failed", "error", err)
		os.Exit(1)
	}
	defer func() {
		if err := store.Close(); err != nil {
			logger.Warn("redis close failed", "error", err)
		}
	}()

	hub := signalhub.NewHub(store, logger)
	handler := httpapi.NewHandler(cfg, store, hub, logger)

	httpServer := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		logger.Info("server listening", "addr", cfg.HTTPAddr)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server failed", "error", err)
			os.Exit(1)
		}
	}()

	shutdownSig := make(chan os.Signal, 1)
	osSignal.Notify(shutdownSig, os.Interrupt, syscall.SIGTERM)
	<-shutdownSig

	logger.Info("shutdown signal received")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := httpServer.Shutdown(ctx); err != nil {
		logger.Error("graceful shutdown failed", "error", err)
		os.Exit(1)
	}

	logger.Info("server stopped")
}
