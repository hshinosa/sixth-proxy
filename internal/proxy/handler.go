package proxy

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
)

func WriteJSON(ctx context.Context, w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
	LoggerFromContext(ctx).Debug("json response written", "status", status)
}

func WriteError(ctx context.Context, w http.ResponseWriter, status int, msg string) {
	WriteJSON(ctx, w, status, map[string]any{"error": map[string]string{"message": msg}})
	LoggerFromContext(ctx).Warn("request error", "status", status, "message", msg)
}

func BuildMux(client *Client) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", client.HandleModels)
	mux.HandleFunc("POST /v1/chat/completions", client.HandleChatCompletions)
	mux.HandleFunc("GET /health", client.HandleHealth)
	mux.HandleFunc("GET /", client.HandleRoot)
	return mux
}

func WithLoggingDefault(logger *slog.Logger) {
	slog.SetDefault(logger)
}
