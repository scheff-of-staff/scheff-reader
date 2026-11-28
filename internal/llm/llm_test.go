package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func serve(t *testing.T, status int, content string, got *map[string]any) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer k" {
			t.Errorf("request %s auth %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		_ = json.NewDecoder(r.Body).Decode(got)
		w.WriteHeader(status)
		if status != 200 {
			_, _ = w.Write([]byte("upstream down " + strings.Repeat("x", 300)))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": content}}}})
	}))
	t.Cleanup(srv.Close)
	return New(srv.URL+"/", "k", "research-utility")
}

func TestJSONRequestShape(t *testing.T) {
	var got map[string]any
	c := serve(t, 200, `{"matches":[]}`, &got)
	var out map[string]any
	if err := c.JSON(context.Background(), "SYS", "USER", 3000, &out); err != nil {
		t.Fatal(err)
	}
	if got["model"] != "research-utility" || got["temperature"] != 0.0 || got["max_tokens"] != 3000.0 {
		t.Fatalf("body = %v", got)
	}
	if rf := got["response_format"].(map[string]any); rf["type"] != "json_object" {
		t.Fatalf("response_format = %v", rf)
	}
	msgs := got["messages"].([]any)
	if msgs[0].(map[string]any)["content"] != "SYS" || msgs[1].(map[string]any)["content"] != "USER" {
		t.Fatalf("messages = %v", msgs)
	}
}

func TestJSONFencesAndEmpty(t *testing.T) {
	var got map[string]any
	c := serve(t, 200, "```json\n{\"a\": 1}\n```", &got)
	var out map[string]any
	if err := c.JSON(context.Background(), "s", "u", 10, &out); err != nil || out["a"] != 1.0 {
		t.Fatalf("out = %v %v", out, err)
	}
	c = serve(t, 200, "", &got)
	out = nil
	if err := c.JSON(context.Background(), "s", "u", 10, &out); err != nil || len(out) != 0 {
		t.Fatalf("empty content should decode as {}: %v %v", out, err)
	}
	c = serve(t, 200, "not json", &got)
	if err := c.JSON(context.Background(), "s", "u", 10, &out); err == nil {
		t.Fatal("non-JSON content accepted")
	}
}

func TestJSONHTTPError(t *testing.T) {
	var got map[string]any
	c := serve(t, 500, "", &got)
	var out map[string]any
	err := c.JSON(context.Background(), "s", "u", 10, &out)
	if err == nil || !strings.HasPrefix(err.Error(), "llm HTTP 500: upstream down") || len(err.Error()) > 230 {
		t.Fatalf("err = %v", err)
	}
}

func TestNotConfigured(t *testing.T) {
	var out map[string]any
	if err := New("", "", "").JSON(context.Background(), "s", "u", 10, &out); err == nil {
		t.Fatal("unconfigured client accepted")
	}
}
