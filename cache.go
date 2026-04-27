package main

import (
	"sync"
	"time"
)

type modelCacheEntry struct {
	statusCode int
	body       []byte
	headers    map[string]string
	expiresAt  time.Time
}

type modelCache struct {
	mu    sync.RWMutex
	entry modelCacheEntry
	has   bool
}

func newModelCache() *modelCache { return &modelCache{} }

func (c *modelCache) get() (modelCacheEntry, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.has || time.Now().After(c.entry.expiresAt) {
		return modelCacheEntry{}, false
	}
	return c.entry, true
}

func (c *modelCache) set(statusCode int, body []byte, headers map[string]string, ttl time.Duration) {
	clone := make(map[string]string, len(headers))
	for k, v := range headers {
		clone[k] = v
	}
	c.mu.Lock()
	c.entry = modelCacheEntry{
		statusCode: statusCode,
		body:       append([]byte(nil), body...),
		headers:    clone,
		expiresAt:  time.Now().Add(ttl),
	}
	c.has = true
	c.mu.Unlock()
}
