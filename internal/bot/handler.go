package bot

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"

	"llmtexer/internal/config"
	"llmtexer/internal/llm"
	"llmtexer/internal/renderer"
)

const (
	welcomeMessage = `Welcome to the OCR LaTeX Bot!

Send me a photo of a mathematical formula or equation, and I will:
1. Convert the image to latex code
2. Render it back as a clean image
3. Return both the rendered image and the raw LaTeX code

Alternatively, you can send me raw LaTeX code directly, and I will render it for you.

Commands:
/start - Show this welcome message
/help  - Show this welcome message`

	downloadTimeout = 30 * time.Second
)

// downloadHTTPClient is a dedicated HTTP client with a timeout used for
// downloading Telegram files. Using a dedicated client (rather than
// http.DefaultClient) ensures a bounded timeout on every download request.
var downloadHTTPClient = &http.Client{
	Timeout: 60 * time.Second,
}

// Bot wires together the Telegram API, LLM client, and LaTeX renderer.
type Bot struct {
	api      *tgbotapi.BotAPI
	cfg      *config.Config
	llm      *llm.Client
	renderer *renderer.Renderer
}

// New creates a new Bot instance.
func New(cfg *config.Config, llmClient *llm.Client, rend *renderer.Renderer) (*Bot, error) {
	api, err := tgbotapi.NewBotAPI(cfg.TelegramBotToken)
	if err != nil {
		return nil, fmt.Errorf("create telegram bot api: %w", err)
	}

	slog.Info("Authorized on Telegram", "username", api.Self.UserName)

	return &Bot{
		api:      api,
		cfg:      cfg,
		llm:      llmClient,
		renderer: rend,
	}, nil
}

// Run starts the long-polling update loop and blocks until the context is cancelled.
func (b *Bot) Run(ctx context.Context) error {
	u := tgbotapi.NewUpdate(0)
	u.Timeout = 60

	updates := b.api.GetUpdatesChan(u)

	for {
		select {
		case <-ctx.Done():
			b.api.StopReceivingUpdates()
			return ctx.Err()
		case update, ok := <-updates:
			if !ok {
				return nil
			}
			go b.handleUpdate(update)
		}
	}
}

// handleUpdate dispatches a single Telegram update.
func (b *Bot) handleUpdate(update tgbotapi.Update) {
	if update.Message == nil {
		return
	}

	msg := update.Message
	userID := msg.From.ID
	chatID := msg.Chat.ID

	// Determine if user is authorized for the configured model.
	// Unauthorized users will be routed to the free model.
	isAuthorized := b.cfg.IsUserAllowed(userID)
	if !isAuthorized {
		slog.Info("Unauthorized user routed to free model",
			"user_id", userID,
			"username", msg.From.UserName,
			"model", b.cfg.FreeModel,
		)
	}

	// Command handling.
	if msg.IsCommand() {
		switch msg.Command() {
		case "start", "help":
			b.sendText(chatID, welcomeMessage)
		default:
			b.sendText(chatID, "Unknown command. Send /help for usage instructions.")
		}
		return
	}

	// Photo handling.
	if msg.Photo != nil && len(msg.Photo) > 0 {
		b.handlePhoto(msg, isAuthorized)
		return
	}

	// Text handling (if no photo).
	if msg.Text != "" {
		b.handleText(msg)
		return
	}

	// Any other message type.
	b.sendText(chatID, "Please send a photo of a mathematical formula or raw LaTeX code.")
}

// handleText processes a plain text message as LaTeX code.
func (b *Bot) handleText(msg *tgbotapi.Message) {
	b.renderAndSend(msg.Chat.ID, msg.Text, msg.MessageID, false)
}

// handlePhoto processes an incoming photo message end-to-end.
// The isAuthorized parameter determines which model to use: authorized users get the
// configured model, while unauthorized users are routed to the free model.
func (b *Bot) handlePhoto(msg *tgbotapi.Message, isAuthorized bool) {
	chatID := msg.Chat.ID

	// Send a "processing" indicator so the user knows we're working.
	processingMsg := tgbotapi.NewMessage(chatID, "⏳ Processing your image...")
	processingMsg.ReplyToMessageID = msg.MessageID
	sent, err := b.api.Send(processingMsg)
	if err != nil {
		slog.Warn("Failed to send processing message", "error", err)
	}

	// Delete the "processing" message when done (best-effort).
	defer func() {
		if sent.MessageID != 0 {
			del := tgbotapi.NewDeleteMessage(chatID, sent.MessageID)
			_, _ = b.api.Request(del)
		}
	}()

	// Download the highest-resolution photo (last element in the array).
	photos := msg.Photo
	largest := photos[len(photos)-1]

	imageBytes, err := b.downloadFile(largest.FileID)
	if err != nil {
		slog.Error("Failed to download photo", "file_id", largest.FileID, "error", err)
		b.sendText(chatID, "❌ Failed to download your image. Please try again.")
		return
	}

	// Determine model based on authorization status.
	// Authorized users use the configured model; unauthorized users use the free model.
	var modelOverride string
	if !isAuthorized {
		modelOverride = b.cfg.FreeModel
	}

	// Extract LaTeX via LLM.
	// Use large timeout here, timeout from the config is used inside.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()

	latex, err := b.llm.ExtractLatexWithModel(ctx, imageBytes, modelOverride)
	if err != nil {
		slog.Error("LLM extraction failed", "user_id", msg.From.ID, "model", modelOverride, "error", err)
		b.sendText(chatID, "❌ Failed to extract LaTeX from the image. Please try again.")
		return
	}

	slog.Info("Extracted LaTeX", "user_id", msg.From.ID, "model", modelOverride, "latex", latex)

	if latex == "" {
		b.sendText(chatID, "❌ No LaTeX content found in the image")
		return
	}

	b.renderAndSend(chatID, latex, msg.MessageID, true)
}

// renderAndSend is a common helper to render LaTeX and send the result back to the user.
func (b *Bot) renderAndSend(chatID int64, latex string, replyToID int, sendRaw bool) {
	// Send a "rendering" indicator.
	renderMsg := tgbotapi.NewMessage(chatID, "⏳ Rendering LaTeX...")
	renderMsg.ReplyToMessageID = replyToID
	sent, err := b.api.Send(renderMsg)
	if err != nil {
		slog.Warn("Failed to send rendering message", "error", err)
	}

	// Delete the "rendering" message when done (best-effort).
	defer func() {
		if sent.MessageID != 0 {
			del := tgbotapi.NewDeleteMessage(chatID, sent.MessageID)
			_, _ = b.api.Request(del)
		}
	}()

	// Render LaTeX to PNG.
	pngBytes, err := b.renderer.Render(latex)
	if err != nil {
		slog.Error("Render failed", "chat_id", chatID, "error", err)
		b.sendText(chatID, fmt.Sprintf(
			"❌ Failed to render the LaTeX. The code was:\n\n`%s`",
			latex,
		))
		return
	}

	// Send the rendered PNG image.
	photoMsg := tgbotapi.NewPhoto(chatID, tgbotapi.FileBytes{
		Name:  "formula.png",
		Bytes: pngBytes,
	})
	photoMsg.Caption = "✅ Done"
	photoMsg.ReplyToMessageID = replyToID
	if _, err := b.api.Send(photoMsg); err != nil {
		slog.Error("Failed to send rendered photo", "error", err)
		b.sendText(chatID, "❌ Failed to send the rendered image.")
		return
	}

	// Send the raw LaTeX code as a formatted text message only if requested (e.g. for OCR).
	if sendRaw {
		latexMsg := tgbotapi.NewMessage(chatID, fmt.Sprintf("📝 LaTeX code:\n\n```\n%s\n```", latex))
		latexMsg.ParseMode = tgbotapi.ModeMarkdown
		latexMsg.ReplyToMessageID = replyToID
		if _, err := b.api.Send(latexMsg); err != nil {
			slog.Warn("Failed to send LaTeX text", "error", err)
		}
	}
}

// downloadFile fetches a Telegram file by its FileID and returns the raw bytes.
func (b *Bot) downloadFile(fileID string) ([]byte, error) {
	fileConfig := tgbotapi.FileConfig{FileID: fileID}
	file, err := b.api.GetFile(fileConfig)
	if err != nil {
		return nil, fmt.Errorf("get file info: %w", err)
	}

	fileURL := file.Link(b.cfg.TelegramBotToken)

	ctx, cancel := context.WithTimeout(context.Background(), downloadTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fileURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create download request: %w", err)
	}

	resp, err := downloadHTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download file: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download returned status %d", resp.StatusCode)
	}

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read file body: %w", err)
	}

	return data, nil
}

// sendText is a helper that sends a plain text message to a chat.
func (b *Bot) sendText(chatID int64, text string) {
	msg := tgbotapi.NewMessage(chatID, text)
	if _, err := b.api.Send(msg); err != nil {
		slog.Warn("Failed to send message", "chat_id", chatID, "error", err)
	}
}
