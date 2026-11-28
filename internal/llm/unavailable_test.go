package llm

import (
	"context"
	"errors"
	"testing"
)

// P5c: an outage is retried by the caller (scheff-intake re-delivers the
// newsletter), so it must be told apart from a model that answered
// badly, which is recorded and not retried.

func TestUnavailableStatuses(t *testing.T) {
	var out map[string]any
	for _, code := range []int{408, 429, 500, 502, 503, 504} {
		var got map[string]any
		err := serve(t, code, "", &got).JSON(context.Background(), "s", "u", 10, &out)
		if !IsUnavailable(err) {
			t.Errorf("HTTP %d: IsUnavailable(%v) = false", code, err)
		}
		// The message is unchanged (logged and recorded elsewhere).
		if err == nil || err.Error()[:12] != "llm HTTP "+itoa3(code) {
			t.Errorf("HTTP %d: err = %v", code, err)
		}
	}
	for _, code := range []int{400, 401, 403, 404, 422} {
		var got map[string]any
		err := serve(t, code, "", &got).JSON(context.Background(), "s", "u", 10, &out)
		if err == nil || IsUnavailable(err) {
			t.Errorf("HTTP %d: err = %v, unavailable = %v; want a permanent error", code, err, IsUnavailable(err))
		}
	}
}

func itoa3(n int) string {
	return string(rune('0'+n/100)) + string(rune('0'+n/10%10)) + string(rune('0'+n%10))
}

func TestUnreachableIsUnavailable(t *testing.T) {
	var out map[string]any
	err := New("http://127.0.0.1:1", "k", "m").JSON(context.Background(), "s", "u", 10, &out)
	if !IsUnavailable(err) {
		t.Fatalf("unreachable: %v", err)
	}
}

func TestNotConfiguredIsUnavailable(t *testing.T) {
	var out map[string]any
	if err := New("", "", "").JSON(context.Background(), "s", "u", 10, &out); !IsUnavailable(err) {
		t.Fatalf("unconfigured: %v", err)
	}
}

func TestBadAnswerIsNotUnavailable(t *testing.T) {
	var out map[string]any
	var got map[string]any
	if err := serve(t, 200, "not json", &got).JSON(context.Background(), "s", "u", 10, &out); err == nil || IsUnavailable(err) {
		t.Fatalf("non-JSON answer: %v", err)
	}
	if IsUnavailable(nil) || IsUnavailable(errors.New("llm HTTP 500: a plain error")) {
		t.Fatal("only the client's own outage errors are unavailable")
	}
}

func TestCancelledIsNotUnavailable(t *testing.T) {
	// The caller gave up (its own context); that's not an outage to retry here.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out map[string]any
	var got map[string]any
	if err := serve(t, 200, "{}", &got).JSON(ctx, "s", "u", 10, &out); err == nil || IsUnavailable(err) {
		t.Fatalf("cancelled: %v", err)
	}
}
