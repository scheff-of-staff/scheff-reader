package web

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// P5c: a model outage answers 503, which scheff-intake retries on its
// next poll; nothing is recorded, so the retry is processed.

type outageErr struct{}

func (outageErr) Error() string     { return "llm HTTP 503: upstream down" }
func (outageErr) Unavailable() bool { return true }

type switchModel struct{ down bool }

func (m *switchModel) JSON(_ context.Context, _, _ string, _ int, out any) error {
	if m.down {
		return outageErr{}
	}
	return json.Unmarshal([]byte(`{"stories":[{"title":"A real story","highlight":"Something happened.","url":"https://example.org/story","score":8,"interest":""}]}`), out)
}

func TestNewsletterAPIOutageIs503ThenRetried(t *testing.T) {
	m := &switchModel{down: true}
	e := newNewsletterEnv(t, m)
	rec := postNewsletter(e, testIntakeToken, goodNewsletter)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "model unavailable") {
		t.Fatalf("outage: %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "upstream down") {
		t.Fatal("the upstream error text must not be echoed")
	}
	m.down = false
	rec = postNewsletter(e, testIntakeToken, goodNewsletter)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"result":"included"`) {
		t.Fatalf("retry: %d %s", rec.Code, rec.Body)
	}
}
