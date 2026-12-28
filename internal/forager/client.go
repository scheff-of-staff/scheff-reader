// Package forager is a thin client for the forager gather service
// (github.com/scheff-of-staff/scheff-forager, contract 0.6). The reader uses
// it for web search per interest (provider "tavily") and to fetch and
// summarise RSS matches (provider "seeds"), with its own caller token.
//
// Only the fields the reader uses are declared; unknown fields in
// forager's response are ignored.
package forager

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/scheff-of-staff/scheff-reader/internal/usage"
)

// Scope bounds a run.
type Scope struct {
	MaxDocs        int `json:"max_docs"`
	TimeWindowDays int `json:"time_window_days,omitempty"`
}

// Request is a GatherRequest.
type Request struct {
	ID        string   `json:"id"`
	Directive string   `json:"directive"`
	Queries   []string `json:"queries,omitempty"`
	Seeds     []string `json:"seeds,omitempty"`
	Scope     Scope    `json:"scope"`
	Providers []string `json:"providers"`
}

// Doc is the subset of an EvidenceDoc the reader uses.
type Doc struct {
	Source struct {
		URL string `json:"url"`
		Via string `json:"via"`
	} `json:"source"`
	Title       string   `json:"title"`
	Summary     string   `json:"summary"`
	People      []string `json:"people"`
	PublishedAt string   `json:"published_at"`
	Weight      float64  `json:"weight"`
	Validity    *float64 `json:"validity"` // nil when absent
}

// Error is a per-document failure that did not fail the run.
type Error struct {
	URL     string `json:"url"`
	Stage   string `json:"stage"`
	Message string `json:"message"`
}

// Result is a GatherResult.
type Result struct {
	Docs   []Doc   `json:"docs"`
	Errors []Error `json:"errors"`
}

// Client calls POST /gather synchronously.
type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

// New returns a client. The timeout matches the workflow's 330 s per
// call (forager's own ceiling is 5 minutes).
func New(baseURL, token string) *Client {
	return &Client{BaseURL: strings.TrimRight(baseURL, "/"), Token: token, HTTP: &http.Client{Timeout: 330 * time.Second}}
}

// labelled is a request with the usage labels the context carries
// (contract 0.6), each left out when there are none: an older forager
// refuses fields it doesn't know.
type labelled struct {
	Request
	Tags    []string `json:"tags,omitempty"`
	Session string   `json:"session,omitempty"`
}

// Gather runs one request, with ctx's usage labels, which forager puts
// on the model calls it makes for it. A non-200 answer is an error whose
// message matches the workflow's ("forager HTTP <code>: <body start>").
func (c *Client) Gather(ctx context.Context, req Request) (*Result, error) {
	labels := usage.From(ctx).Clean()
	body, err := json.Marshal(labelled{Request: req, Tags: labels.Tags, Session: labels.Session})
	if err != nil {
		return nil, err
	}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/gather", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	hreq.Header.Set("Content-Type", "application/json")
	hreq.Header.Set("X-Forager-Token", c.Token)
	resp, err := c.HTTP.Do(hreq)
	if err != nil {
		return nil, fmt.Errorf("forager unreachable: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, fmt.Errorf("forager read: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		text := string(raw)
		if len(text) > 200 {
			text = text[:200]
		}
		return nil, fmt.Errorf("forager HTTP %d: %s", resp.StatusCode, text)
	}
	var out Result
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("forager response unreadable: %w", err)
	}
	return &out, nil
}
