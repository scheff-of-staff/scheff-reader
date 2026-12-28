// Package llm makes the reader's one model call: JSON-mode chat
// completion through an OpenAI-compatible endpoint (LiteLLM in a Scheff
// stack), used to classify RSS items against interests. The output is
// only parsed as JSON; nothing in it is executed or followed.
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/scheff-of-staff/scheff-reader/internal/usage"
)

// Client posts chat-completion requests.
type Client struct {
	BaseURL string // e.g. http://litellm:4000 (no /v1)
	APIKey  string
	Model   string // model alias, e.g. research-utility
	HTTP    *http.Client
}

// New returns a client (120 s per call, as the workflow used).
func New(baseURL, apiKey, model string) *Client {
	return &Client{BaseURL: strings.TrimRight(baseURL, "/"), APIKey: apiKey, Model: model, HTTP: &http.Client{Timeout: 120 * time.Second}}
}

var (
	fenceOpen  = regexp.MustCompile("(?i)^```(?:json)?\\s*")
	fenceClose = regexp.MustCompile("\\s*```\\s*$")
)

// JSON sends system + user at temperature 0 with response_format
// json_object and decodes the reply into out. An empty reply is {}.
// The usage labels ctx carries go along as headers.
func (c *Client) JSON(ctx context.Context, system, user string, maxTokens int, out any) error {
	if c.BaseURL == "" || c.APIKey == "" || c.Model == "" {
		return unavailableError{errors.New("model endpoint not configured")}
	}
	body, err := json.Marshal(map[string]any{
		"model": c.Model, "temperature": 0, "max_tokens": maxTokens,
		"response_format": map[string]any{"type": "json_object"},
		"messages":        []map[string]string{{"role": "system", "content": system}, {"role": "user", "content": user}},
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.APIKey)
	usage.SetHeaders(ctx, req)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			// The caller gave up; not an outage.
			return fmt.Errorf("llm request cancelled: %w", ctx.Err())
		}
		return unavailableError{fmt.Errorf("llm unreachable: %w", err)}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("llm request cancelled: %w", ctx.Err())
		}
		return unavailableError{fmt.Errorf("llm response cut off: %w", err)}
	}
	if resp.StatusCode != http.StatusOK {
		text := string(raw)
		if len(text) > 200 {
			text = text[:200]
		}
		err := fmt.Errorf("llm HTTP %d: %s", resp.StatusCode, text)
		if retryableStatus(resp.StatusCode) {
			return unavailableError{err}
		}
		return err
	}
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return fmt.Errorf("llm response unreadable: %w", err)
	}
	content := "{}"
	if len(parsed.Choices) > 0 && parsed.Choices[0].Message.Content != "" {
		content = parsed.Choices[0].Message.Content
	}
	content = fenceClose.ReplaceAllString(fenceOpen.ReplaceAllString(content, ""), "")
	if err := json.Unmarshal([]byte(content), out); err != nil {
		return fmt.Errorf("model did not return JSON: %w", err)
	}
	return nil
}
