package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/scheff-of-staff/scheff-reader/internal/usage"
)

// headerModel answers every call with an empty JSON object and keeps
// the headers of the last request.
func headerModel(t *testing.T, got *http.Header) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*got = r.Header.Clone()
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": "{}"}}}})
	}))
	t.Cleanup(srv.Close)
	return New(srv.URL, "k", "research-utility")
}

func TestTheModelCallSendsTheLabels(t *testing.T) {
	var got http.Header
	c := headerModel(t, &got)
	ctx := usage.With(context.Background(), usage.Labels{
		Tags:    []string{"service:reader", "kind:reading", "stage:classify"},
		Session: "reading/gather/20261227T100000Z",
	})
	var out map[string]any
	if err := c.JSON(ctx, "SYS", "USER", 100, &out); err != nil {
		t.Fatal(err)
	}
	if v := got.Get("x-litellm-tags"); v != "service:reader,kind:reading,stage:classify" {
		t.Errorf("tags header %q", v)
	}
	if v := got.Get("x-litellm-session-id"); v != "reading/gather/20261227T100000Z" {
		t.Errorf("session header %q", v)
	}
	if v := got.Get("Authorization"); v != "Bearer k" {
		t.Errorf("authorization %q", v)
	}
	if v := got.Get("Content-Type"); v != "application/json" {
		t.Errorf("content type %q", v)
	}
}

func TestNoLabelsNoLabelHeaders(t *testing.T) {
	var got http.Header
	c := headerModel(t, &got)
	var out map[string]any
	if err := c.JSON(context.Background(), "SYS", "USER", 100, &out); err != nil {
		t.Fatal(err)
	}
	if _, ok := got["X-Litellm-Tags"]; ok {
		t.Error("tags header without labels")
	}
	if _, ok := got["X-Litellm-Session-Id"]; ok {
		t.Error("session header without labels")
	}
	if v := got.Get("Authorization"); v != "Bearer k" {
		t.Errorf("authorization %q", v)
	}
}
