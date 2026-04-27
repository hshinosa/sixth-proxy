package main

import (
	"context"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/joho/godotenv"
	"sixth-proxy/internal/proxy"
)

func main() {
	_ = godotenv.Load()

	cfg, err := proxy.LoadConfig()
	if err != nil {
		log.Fatal(err)
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	proxy.WithLoggingDefault(logger)
	logger.Info("starting sixth-proxy", "listen", cfg.ListenAddr, "backend", cfg.SixthBase)
	if cfg.InboundAPIKey == "" {
		logger.Warn("OPENAI_API_KEY not set; inbound API key validation disabled")
	}

	client := proxy.NewClient(cfg, logger)
	mux := proxy.BuildMux(client)
	handler := proxy.LoggingMiddleware(proxy.RequestIDMiddleware(logger, proxy.AuthMiddleware(cfg, proxy.CORSMiddleware(mux))))

	server := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           handler,
		ReadTimeout:       15 * time.Second,
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      10 * time.Minute,
		IdleTimeout:       120 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	serverErr := make(chan error, 1)
	go func() {
		logger.Info("proxy listening", "addr", cfg.ListenAddr)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			serverErr <- err
			return
		}
		serverErr <- nil
	}()

	select {
	case <-ctx.Done():
		logger.Info("shutdown signal received")
	case err := <-serverErr:
		if err != nil {
			log.Fatal(err)
		}
		return
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		logger.Error("graceful shutdown failed", "error", err)
		_ = server.Close()
	}
	if err := <-serverErr; err != nil {
		log.Fatal(err)
	}
	logger.Info("shutdown complete")
}
