package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
)

func writeJSON(ctx context.Context, w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
	loggerFromContext(ctx).Debug("json response written", "status", status)
}

func writeError(ctx context.Context, w http.ResponseWriter, status int, msg string) {
	writeJSON(ctx, w, status, map[string]any{"error": map[string]string{"message": msg}})
	loggerFromContext(ctx).Warn("request error", "status", status, "message", msg)
}

func buildMux(client *proxyClient) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", client.handleModels)
	mux.HandleFunc("POST /v1/chat/completions", client.handleChatCompletions)
	mux.HandleFunc("GET /health", client.handleHealth)
	mux.HandleFunc("GET /", client.handleRoot)
	return mux
}

func withLoggingDefault(logger *slog.Logger) {
	slog.SetDefault(logger)
}
