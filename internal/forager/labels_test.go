package forager

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/scheff-of-staff/scheff-reader/internal/usage"
)

// gatherBody answers every gather with no documents and keeps the last
// request body, decoded fresh each time.
func gatherBody(t *testing.T) (*Client, *map[string]any) {
	t.Helper()
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var fresh map[string]any
		if err := json.Unmarshal(raw, &fresh); err != nil {
			t.Errorf("request body: %v", err)
		}
		got = fresh
		_, _ = w.Write([]byte(`{"docs":[],"errors":[]}`))
	}))
	t.Cleanup(srv.Close)
	return New(srv.URL, "reading-token"), &got
}

var webRequest = Request{
	ID: "reading-x", Directive: "d", Queries: []string{"q"},
	Scope: Scope{MaxDocs: 4, TimeWindowDays: 7}, Providers: []string{"tavily"},
}

func TestGatherSendsTheLabels(t *testing.T) {
	c, got := gatherBody(t)
	ctx := usage.With(context.Background(), usage.Labels{
		Tags:    []string{"service:reader", "kind:reading", "Bad Tag"},
		Session: "reading/gather/20261227T100000Z",
	})
	if _, err := c.Gather(ctx, webRequest); err != nil {
		t.Fatal(err)
	}
	var tags []string
	for _, v := range (*got)["tags"].([]any) {
		tags = append(tags, v.(string))
	}
	if want := []string{"service:reader", "kind:reading"}; !slices.Equal(tags, want) {
		t.Errorf("tags %v, want %v", tags, want)
	}
	if s := (*got)["session"]; s != "reading/gather/20261227T100000Z" {
		t.Errorf("session %v", s)
	}
	// The request itself still goes out whole.
	if (*got)["id"] != "reading-x" || (*got)["directive"] != "d" || (*got)["queries"].([]any)[0] != "q" {
		t.Errorf("body = %v", *got)
	}
	if scope := (*got)["scope"].(map[string]any); scope["max_docs"] != 4.0 || scope["time_window_days"] != 7.0 {
		t.Errorf("scope = %v", scope)
	}
}

func TestGatherWithoutLabelsSendsNeitherField(t *testing.T) {
	c, got := gatherBody(t)
	if _, err := c.Gather(context.Background(), webRequest); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"tags", "session"} {
		if _, ok := (*got)[k]; ok {
			t.Errorf("%s sent without labels: an older forager refuses unknown fields", k)
		}
	}
	if (*got)["id"] != "reading-x" {
		t.Errorf("body = %v", *got)
	}
	junk := usage.With(context.Background(), usage.Labels{Tags: []string{"No:good"}, Session: "not a session"})
	if _, err := c.Gather(junk, webRequest); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"tags", "session"} {
		if _, ok := (*got)[k]; ok {
			t.Errorf("%s sent when every label was invalid", k)
		}
	}
}
