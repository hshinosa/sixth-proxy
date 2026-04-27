package proxy

import (
	"sync"
	"time"
)

type ModelCacheEntry struct {
	StatusCode int
	Body       []byte
	Headers    map[string]string
	expiresAt  time.Time
}

type ModelCache struct {
	mu    sync.RWMutex
	entry ModelCacheEntry
	has   bool
}

func NewModelCache() *ModelCache { return &ModelCache{} }

func (c *ModelCache) Get() (ModelCacheEntry, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.has || time.Now().After(c.entry.expiresAt) {
		return ModelCacheEntry{}, false
	}
	return c.entry, true
}

func (c *ModelCache) Set(statusCode int, body []byte, headers map[string]string, ttl time.Duration) {
	clone := make(map[string]string, len(headers))
	for k, v := range headers {
		clone[k] = v
	}
	c.mu.Lock()
	c.entry = ModelCacheEntry{
		StatusCode: statusCode,
		Body:       append([]byte(nil), body...),
		Headers:    clone,
		expiresAt:  time.Now().Add(ttl),
	}
	c.has = true
	c.mu.Unlock()
}
