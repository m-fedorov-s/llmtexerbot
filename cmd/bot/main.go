package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"llmtexer/internal/bot"
	"llmtexer/internal/config"
	"llmtexer/internal/llm"
	"llmtexer/internal/renderer"
)

func main() {
	// Load configuration from environment variables.
	cfg, err := config.Load()
	if err != nil {
		slog.Error("Failed to load configuration", "error", err)
		os.Exit(1)
	}

	// Configure slog based on LOG_LEVEL.
	setupLogger(cfg.LogLevel)

	slog.Info("Starting OCR LaTeX Bot",
		"model", cfg.LLMModel,
		"render_timeout", cfg.RenderTimeout,
		"allowed_users", len(cfg.AllowedUserIDs),
	)

	// Wire up dependencies.
	llmClient := llm.NewClient(cfg.OpenRouterAPIKey, cfg.LLMModel)
	rend := renderer.New(cfg.RenderTimeout)

	telegramBot, err := bot.New(cfg, llmClient, rend)
	if err != nil {
		slog.Error("Failed to create bot", "error", err)
		os.Exit(1)
	}

	// Graceful shutdown on SIGINT / SIGTERM.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	slog.Info("Bot is running. Press Ctrl+C to stop.")

	if err := telegramBot.Run(ctx); err != nil && err != context.Canceled {
		slog.Error("Bot exited with error", "error", err)
		os.Exit(1)
	}

	slog.Info("Bot stopped gracefully.")
}

// setupLogger configures the global slog logger based on the given level string.
func setupLogger(level string) {
	var lvl slog.Level
	switch level {
	case "debug":
		lvl = slog.LevelDebug
	case "warn", "warning":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}

	handler := slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: lvl,
	})
	slog.SetDefault(slog.New(handler))
}
