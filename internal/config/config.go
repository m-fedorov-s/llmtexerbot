package config

import (
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds all application configuration loaded from environment variables.
type Config struct {
	TelegramBotToken  string
	OpenRouterAPIKey  string
	AllowedUserIDs    map[int64]bool
	LLMModel          string
	FreeModel         string
	OpenRouterTimeout time.Duration
	RenderTimeout     time.Duration
	LogLevel          string
}

// Load reads configuration from environment variables and returns a validated Config.
func Load() (*Config, error) {
	token := os.Getenv("TELEGRAM_BOT_TOKEN")
	if token == "" {
		return nil, fmt.Errorf("TELEGRAM_BOT_TOKEN is required")
	}

	apiKey := os.Getenv("OPENROUTER_API_KEY")
	if apiKey == "" {
		return nil, fmt.Errorf("OPENROUTER_API_KEY is required")
	}

	allowedRaw := os.Getenv("ALLOWED_USER_IDS")
	allowedIDs := make(map[int64]bool)
	if allowedRaw != "" {
		for _, part := range strings.Split(allowedRaw, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			id, err := strconv.ParseInt(part, 10, 64)
			if err != nil {
				return nil, fmt.Errorf("invalid user ID %q in ALLOWED_USER_IDS: %w", part, err)
			}
			allowedIDs[id] = true
		}
	}

	model := os.Getenv("LLM_MODEL")
	if model == "" {
		slog.Warn("No llm model found in env, using gpt-5-nano")
		model = "openai/gpt-5-nano"
	}

	freeModel := os.Getenv("FREE_LLM_MODEL")
	if freeModel == "" {
		freeModel = "qwen/qwen3-vl-235b-a22b-thinking"
	}

	openRouterTimeout := 5 * time.Minute
	if raw := os.Getenv("OPENROUTER_TIMEOUT"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil {
			return nil, fmt.Errorf("invalid OPENROUTER_TIMEOUT %q: %w", raw, err)
		}
		openRouterTimeout = d
	}

	renderTimeout := 60 * time.Second
	if raw := os.Getenv("RENDER_TIMEOUT"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil {
			return nil, fmt.Errorf("invalid RENDER_TIMEOUT %q: %w", raw, err)
		}
		renderTimeout = d
	}

	logLevel := os.Getenv("LOG_LEVEL")
	if logLevel == "" {
		logLevel = "info"
	}

	return &Config{
		TelegramBotToken:  token,
		OpenRouterAPIKey:  apiKey,
		AllowedUserIDs:    allowedIDs,
		LLMModel:          model,
		FreeModel:         freeModel,
		OpenRouterTimeout: openRouterTimeout,
		RenderTimeout:     renderTimeout,
		LogLevel:          logLevel,
	}, nil
}

// IsUserAllowed returns true if the given Telegram user ID is in the allowed list.
// If the allowed list is empty, all users are allowed.
func (c *Config) IsUserAllowed(userID int64) bool {
	if len(c.AllowedUserIDs) == 0 {
		return true
	}
	if allowed, ok := c.AllowedUserIDs[userID]; ok {
		return allowed
	}
	return false
}
