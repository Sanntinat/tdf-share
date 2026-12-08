package classify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// maxAnswerBytes caps how much of a provider response is read. A
// classification answer is a few hundred bytes.
const maxAnswerBytes = 1 << 20

// ProviderConfig is what every provider needs. Fields that don't apply to a
// provider are ignored.
type ProviderConfig struct {
	// Provider is one of "ollama", "openai" or "anthropic".
	Provider string
	BaseURL  string
	Model    string
	APIKey   string
	Timeout  time.Duration
}

// NewCompleter builds the Completer for the configured provider.
func NewCompleter(cfg ProviderConfig) (Completer, error) {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 60 * time.Second
	}
	client := &http.Client{Timeout: cfg.Timeout}
	switch strings.ToLower(cfg.Provider) {
	case "ollama":
		return &Ollama{BaseURL: orDefault(cfg.BaseURL, "http://localhost:11434"), Model: orDefault(cfg.Model, "llama3.2:3b"), HTTP: client}, nil
	case "openai":
		if cfg.Model == "" {
			return nil, errors.New("LLM_MODEL is required for the openai provider")
		}
		return &OpenAI{BaseURL: orDefault(cfg.BaseURL, "https://api.openai.com/v1"), Model: cfg.Model, APIKey: cfg.APIKey, HTTP: client}, nil
	case "anthropic":
		return NewAnthropic(cfg), nil
	default:
		return nil, fmt.Errorf("unknown LLM provider %q (use ollama, openai or anthropic)", cfg.Provider)
	}
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// postJSON sends body as JSON and decodes a JSON response into out.
func postJSON(ctx context.Context, c *http.Client, url string, headers map[string]string, body, out any) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("encode request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.Do(req)
	if err != nil {
		return fmt.Errorf("call %s: %w", req.URL.Host, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswerBytes))
	if err != nil {
		return fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("%s returned %s", req.URL.Host, resp.Status)
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

// Ollama talks to a local Ollama server. It is the default in docker
// compose, so classification works with no API key and no data leaves the
// machine.
type Ollama struct {
	BaseURL string
	Model   string
	HTTP    *http.Client
}

// Name implements Completer.
func (o *Ollama) Name() string { return "ollama" }

// Complete implements Completer.
func (o *Ollama) Complete(ctx context.Context, system, user string) (string, error) {
	body := map[string]any{
		"model":  o.Model,
		"stream": false,
		"format": "json",
		"messages": []map[string]string{
			{"role": "system", "content": system},
			{"role": "user", "content": user},
		},
		"options": map[string]any{"temperature": 0},
	}
	var out struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	}
	if err := postJSON(ctx, o.HTTP, strings.TrimRight(o.BaseURL, "/")+"/api/chat", nil, body, &out); err != nil {
		return "", err
	}
	return out.Message.Content, nil
}

// OpenAI talks to any server that implements the OpenAI chat completions
// API: OpenAI itself, Azure OpenAI, vLLM, LM Studio, LiteLLM, OpenRouter and
// many others.
type OpenAI struct {
	BaseURL string
	Model   string
	APIKey  string
	HTTP    *http.Client
}

// Name implements Completer.
func (o *OpenAI) Name() string { return "openai" }

// Complete implements Completer.
func (o *OpenAI) Complete(ctx context.Context, system, user string) (string, error) {
	body := map[string]any{
		"model": o.Model,
		"messages": []map[string]string{
			{"role": "system", "content": system},
			{"role": "user", "content": user},
		},
		"response_format": map[string]string{"type": "json_object"},
	}
	headers := map[string]string{}
	if o.APIKey != "" {
		headers["Authorization"] = "Bearer " + o.APIKey
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := postJSON(ctx, o.HTTP, strings.TrimRight(o.BaseURL, "/")+"/chat/completions", headers, body, &out); err != nil {
		return "", err
	}
	if len(out.Choices) == 0 {
		return "", errors.New("openai: empty response")
	}
	return out.Choices[0].Message.Content, nil
}

// DefaultAnthropicModel is used when LLM_MODEL is empty.
const DefaultAnthropicModel = "claude-opus-5-5"

// Anthropic uses the official Anthropic Go SDK. The SDK reads
// ANTHROPIC_API_KEY when no key is configured.
type Anthropic struct {
	client anthropic.Client
	model  string
}

// NewAnthropic builds the Anthropic provider.
func NewAnthropic(cfg ProviderConfig) *Anthropic {
	opts := []option.RequestOption{option.WithRequestTimeout(cfg.Timeout)}
	if cfg.APIKey != "" {
		opts = append(opts, option.WithAPIKey(cfg.APIKey))
	}
	if cfg.BaseURL != "" {
		opts = append(opts, option.WithBaseURL(cfg.BaseURL))
	}
	return &Anthropic{client: anthropic.NewClient(opts...), model: orDefault(cfg.Model, DefaultAnthropicModel)}
}

// Name implements Completer.
func (a *Anthropic) Name() string { return "anthropic" }

// Complete implements Completer.
func (a *Anthropic) Complete(ctx context.Context, system, user string) (string, error) {
	resp, err := a.client.Messages.New(ctx, anthropic.MessageNewParams{
		Model:     a.model,
		MaxTokens: 1024,
		System:    []anthropic.TextBlockParam{{Text: system}},
		Messages: []anthropic.MessageParam{
			anthropic.NewUserMessage(anthropic.NewTextBlock(user)),
		},
		OutputConfig: anthropic.OutputConfigParam{Effort: anthropic.OutputConfigEffortLow},
	})
	if err != nil {
		return "", fmt.Errorf("anthropic: %w", err)
	}
	if resp.StopReason == anthropic.StopReasonRefusal {
		return "", errors.New("anthropic: the model declined to classify this document")
	}
	var b strings.Builder
	for _, block := range resp.Content {
		if t, ok := block.AsAny().(anthropic.TextBlock); ok {
			b.WriteString(t.Text)
		}
	}
	return b.String(), nil
}
