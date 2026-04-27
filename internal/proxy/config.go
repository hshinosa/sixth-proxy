package proxy

import (
	"fmt"
	"os"
	"strings"
	"time"
)

type Config struct {
	ListenAddr    string
	SixthBase     string
	SixthToken    string
	InboundAPIKey string
	ModelName     string
}

func LoadConfig() (Config, error) {
	sixthToken := strings.TrimSpace(os.Getenv("SIXTH_TOKEN"))
	if sixthToken == "" {
		return Config{}, fmt.Errorf("SIXTH_TOKEN environment variable is required")
	}

	cfg := Config{
		ListenAddr:    envOr("LISTEN", ":9090"),
		SixthBase:     strings.TrimRight(envOr("SIXTH_BASE", "https://backend.withsix.co/proxy/azure/openai"), "/"),
		SixthToken:    sixthToken,
		InboundAPIKey: strings.TrimSpace(os.Getenv("OPENAI_API_KEY")),
		ModelName:     envOr("DEFAULT_MODEL", "gpt-5.4-mini"),
	}

	return cfg, nil
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func CacheTTL() time.Duration { return 5 * time.Minute }
