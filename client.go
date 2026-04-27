package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type proxyClient struct {
	cfg        Config
	hc         *http.Client
	logger     *slog.Logger
	modelCache *modelCache
}

func newProxyClient(cfg Config, logger *slog.Logger) *proxyClient {
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   20,
		MaxConnsPerHost:       50,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
	}

	return &proxyClient{
		cfg:        cfg,
		hc:         &http.Client{Transport: transport},
		logger:     logger,
		modelCache: newModelCache(),
	}
}

func (p *proxyClient) handleRoot(w http.ResponseWriter, r *http.Request) {
	writeJSON(r.Context(), w, http.StatusOK, map[string]any{
		"message": "Sixth AI Proxy (Go)",
		"endpoints": map[string]string{
			"models": "/v1/models",
			"chat":   "/v1/chat/completions",
			"health": "/health",
		},
	})
}

func (p *proxyClient) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(r.Context(), w, http.StatusOK, map[string]string{"status": "ok", "backend": p.cfg.SixthBase})
}

func (p *proxyClient) handleModels(w http.ResponseWriter, r *http.Request) {
	if entry, ok := p.modelCache.get(); ok {
		for k, v := range entry.headers {
			w.Header().Set(k, v)
		}
		w.WriteHeader(entry.statusCode)
		_, _ = w.Write(entry.body)
		return
	}

	resp, body, err := p.doUpstreamBuffered(r.Context(), http.MethodGet, p.cfg.SixthBase+"/models", nil, nil)
	if err != nil {
		writeError(r.Context(), w, http.StatusBadGateway, err.Error())
		return
	}
	defer resp.Body.Close()

	headers := map[string]string{"Content-Type": resp.Header.Get("Content-Type")}
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	if rid := resp.Header.Get("X-Request-Id"); rid != "" {
		w.Header().Set("X-Request-Id", rid)
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(body)

	if resp.StatusCode == http.StatusOK {
		p.modelCache.set(resp.StatusCode, body, headers, cacheTTL())
	}
}

func (p *proxyClient) handleChatCompletions(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(r.Context(), w, http.StatusBadRequest, "failed to read request body")
		return
	}
	defer r.Body.Close()

	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		writeError(r.Context(), w, http.StatusBadRequest, "invalid JSON")
		return
	}

	model, _ := payload["model"].(string)
	if model == "" {
		model = p.cfg.ModelName
	}
	payload["model"] = model
	payload["temperature"] = 1

	// Convert max_tokens to max_completion_tokens for Sixth AI compatibility
	if maxTokens, ok := payload["max_tokens"]; ok {
		delete(payload, "max_tokens")
		payload["max_completion_tokens"] = maxTokens
	}

	stream := false
	if s, ok := payload["stream"].(bool); ok {
		stream = s
	}

	patched, _ := json.Marshal(payload)
	upstreamURL := fmt.Sprintf("%s/deployments/%s/chat/completions", p.cfg.SixthBase, url.PathEscape(model))

	if stream {
		resp, err := p.doUpstreamRaw(r.Context(), http.MethodPost, upstreamURL, patched, map[string]string{"Content-Type": "application/json"})
		if err != nil {
			writeError(r.Context(), w, http.StatusBadGateway, err.Error())
			return
		}
		defer resp.Body.Close()
		copyHeader(w.Header(), resp.Header, []string{"Content-Type", "X-Request-Id", "Cache-Control", "Connection"})
		w.Header().Set("X-Request-Id", requestIDFromContext(r.Context()))
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.WriteHeader(resp.StatusCode)
		flushStream(w, resp.Body)
		return
	}

	resp, upstreamBody, err := p.doUpstreamBuffered(r.Context(), http.MethodPost, upstreamURL, patched, map[string]string{"Content-Type": "application/json"})
	if err != nil {
		writeError(r.Context(), w, http.StatusBadGateway, err.Error())
		return
	}
	defer resp.Body.Close()

	copyHeader(w.Header(), resp.Header, []string{"Content-Type", "X-Request-Id", "Cache-Control", "Connection"})
	w.Header().Set("X-Request-Id", requestIDFromContext(r.Context()))

	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	} else {
		w.Header().Set("Content-Type", "application/json")
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(upstreamBody)
}

func (p *proxyClient) doUpstreamBuffered(ctx context.Context, method, target string, body []byte, headers map[string]string) (*http.Response, []byte, error) {
	var lastErr error
	backoff := 300 * time.Millisecond
	for attempt := 0; attempt < 4; attempt++ {
		resp, respBody, err := p.doOnceBuffered(ctx, method, target, body, headers)
		if err == nil {
			if retryableStatus(resp.StatusCode) {
				retryAfter := parseRetryAfter(resp.Header.Get("Retry-After"))
				resp.Body.Close()
				if attempt < 3 {
					sleepWithBackoff(ctx, retryAfter, backoff)
					backoff *= 2
					continue
				}
			}
			return resp, respBody, nil
		}

		lastErr = err
		if !isTransientNetErr(err) || attempt == 3 {
			break
		}
		sleepWithBackoff(ctx, 0, backoff)
		backoff *= 2
	}
	if lastErr == nil {
		lastErr = errors.New("upstream request failed")
	}
	return nil, nil, lastErr
}

func (p *proxyClient) doUpstreamRaw(ctx context.Context, method, target string, body []byte, headers map[string]string) (*http.Response, error) {
	resp, err := p.doOnceRaw(ctx, method, target, body, headers)
	if err != nil {
		return nil, err
	}
	return resp, nil
}

func (p *proxyClient) doOnceRaw(ctx context.Context, method, target string, body []byte, headers map[string]string) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+p.cfg.SixthToken)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if rid := requestIDFromContext(ctx); rid != "" {
		req.Header.Set("X-Request-Id", rid)
	}

	resp, err := p.hc.Do(req)
	if err != nil {
		return nil, err
	}
	return resp, nil
}

func (p *proxyClient) doOnceBuffered(ctx context.Context, method, target string, body []byte, headers map[string]string) (*http.Response, []byte, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+p.cfg.SixthToken)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if rid := requestIDFromContext(ctx); rid != "" {
		req.Header.Set("X-Request-Id", rid)
	}

	resp, err := p.hc.Do(req)
	if err != nil {
		return nil, nil, err
	}

	respBody, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		resp.Body.Close()
		return nil, nil, readErr
	}
	resp.Body.Close()
	return resp, respBody, nil
}

func retryableStatus(status int) bool {
	switch status {
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout, http.StatusTooManyRequests:
		return true
	default:
		return false
	}
}

func isTransientNetErr(err error) bool {
	if err == nil {
		return false
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return netErr.Timeout() || netErr.Temporary()
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "connection reset") || strings.Contains(msg, "eof") || strings.Contains(msg, "timeout") || strings.Contains(msg, "temporar")
}

func parseRetryAfter(v string) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		d := time.Until(t)
		if d > 0 {
			return d
		}
	}
	return 0
}

func sleepWithBackoff(ctx context.Context, retryAfter, backoff time.Duration) {
	d := backoff
	if retryAfter > d {
		d = retryAfter
	}
	if d <= 0 {
		return
	}
	jitter := time.Duration(rand.Int63n(int64(d/5 + 1)))
	t := time.NewTimer(d + jitter)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

func flushStream(w http.ResponseWriter, body io.Reader) {
	flusher, _ := w.(http.Flusher)
	buf := make([]byte, 4096)
	for {
		n, err := body.Read(buf)
		if n > 0 {
			_, _ = w.Write(buf[:n])
			if flusher != nil {
				flusher.Flush()
			}
		}
		if err != nil {
			return
		}
	}
}

func copyHeader(dst http.Header, src http.Header, keys []string) {
	for _, key := range keys {
		if v := src.Get(key); v != "" {
			dst.Set(key, v)
		}
	}
}

func requestIDFromContext(ctx context.Context) string {
	if v, ok := ctx.Value(requestIDKey).(string); ok {
		return v
	}
	return ""
}
