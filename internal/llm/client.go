package llm

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	openRouterEndpoint = "https://openrouter.ai/api/v1/chat/completions"
	systemPrompt       = "You are a LaTeX expert. Extract the mathematical formula or problem from the image and return ONLY the LaTeX code. Do not include markdown code fences, explanations, or any text other than the LaTeX code itself."
	httpTimeout        = 60 * time.Second
	defaultMaxTokens   = 2048
	defaultTemperature = 0.2
)

// Client is an OpenRouter API client with vision support.
type Client struct {
	apiKey     string
	model      string
	httpClient *http.Client
}

// NewClient creates a new OpenRouter LLM client.
func NewClient(apiKey, model string) *Client {
	return &Client{
		apiKey: apiKey,
		model:  model,
		httpClient: &http.Client{
			Timeout: httpTimeout,
		},
	}
}

// --- Request types ---

// imageURLContent holds the URL for an image content part.
type imageURLContent struct {
	URL string `json:"url"`
}

// contentPart represents a single part of a multi-modal message content.
type contentPart struct {
	Type     string           `json:"type"`
	Text     string           `json:"text,omitempty"`
	ImageURL *imageURLContent `json:"image_url,omitempty"`
}

// chatMessage represents a single message in the conversation.
type chatMessage struct {
	Role    string      `json:"role"`
	Content interface{} `json:"content"` // string or []contentPart
}

// chatRequest is the full request body sent to OpenRouter.
type chatRequest struct {
	Model       string        `json:"model"`
	Messages    []chatMessage `json:"messages"`
	MaxTokens   int           `json:"max_tokens"`
	Temperature float64       `json:"temperature"`
}

// --- Response types ---

// responseMessage is the assistant message returned in a choice.
type responseMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// choice represents one completion choice.
type choice struct {
	Index        int             `json:"index"`
	FinishReason string          `json:"finish_reason"`
	Message      responseMessage `json:"message"`
}

// usage holds token usage statistics.
type usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// apiError represents an error returned by the OpenRouter API.
type apiError struct {
	Message string `json:"message"`
	Code    int    `json:"code,omitempty"`
}

// chatResponse is the full response body from OpenRouter.
type chatResponse struct {
	ID      string    `json:"id"`
	Object  string    `json:"object"`
	Created int64     `json:"created"`
	Model   string    `json:"model"`
	Choices []choice  `json:"choices"`
	Usage   usage     `json:"usage"`
	Error   *apiError `json:"error,omitempty"`
}

// ExtractLatex sends the image bytes to OpenRouter and returns the extracted LaTeX string.
func (c *Client) ExtractLatex(ctx context.Context, imageBytes []byte) (string, error) {
	encoded := base64.StdEncoding.EncodeToString(imageBytes)
	dataURL := "data:image/jpeg;base64," + encoded

	req := chatRequest{
		Model:       c.model,
		MaxTokens:   defaultMaxTokens,
		Temperature: defaultTemperature,
		Messages: []chatMessage{
			{
				Role:    "system",
				Content: systemPrompt,
			},
			{
				Role: "user",
				Content: []contentPart{
					{
						Type: "text",
						Text: "Extract the LaTeX from this image.",
					},
					{
						Type:     "image_url",
						ImageURL: &imageURLContent{URL: dataURL},
					},
				},
			},
		},
	}

	body, err := json.Marshal(req)
	if err != nil {
		return "", fmt.Errorf("marshal request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, openRouterEndpoint, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("create http request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)
	httpReq.Header.Set("X-Title", "OCR LaTeX Bot")

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return "", fmt.Errorf("http request: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("read response body: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("openrouter returned status %d: %s", resp.StatusCode, string(respBody))
	}

	var chatResp chatResponse
	if err := json.Unmarshal(respBody, &chatResp); err != nil {
		return "", fmt.Errorf("unmarshal response: %w", err)
	}

	if chatResp.Error != nil {
		return "", fmt.Errorf("openrouter error (code %d): %s", chatResp.Error.Code, chatResp.Error.Message)
	}

	if len(chatResp.Choices) == 0 {
		return "", fmt.Errorf("no choices returned from openrouter")
	}

	// Use the first choice (index 0).
	latex := strings.TrimSpace(chatResp.Choices[0].Message.Content)

	// Strip markdown code fences if the model included them despite instructions.
	latex = stripCodeFences(latex)

	return latex, nil
}

// stripCodeFences removes ```latex ... ``` or ``` ... ``` wrappers if present.
func stripCodeFences(s string) string {
	s = strings.TrimSpace(s)
	for _, fence := range []string{"```latex", "```tex", "```"} {
		if strings.HasPrefix(s, fence) {
			s = strings.TrimPrefix(s, fence)
			s = strings.TrimSuffix(s, "```")
			s = strings.TrimSpace(s)
			break
		}
	}
	return s
}
