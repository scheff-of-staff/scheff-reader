package forager

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGather(t *testing.T) {
	var got map[string]any
	var tok string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok = r.Header.Get("X-Forager-Token")
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte(`{"docs":[{"source":{"url":"https://a.example/x","via":"wayback"},"title":"T","summary":"S","people":["P"],"published_at":"2026-11-20","weight":0.81,"validity":0.5,"unknown":1}],"errors":[{"url":"u","stage":"process","message":"m"}]}`))
	}))
	defer srv.Close()
	res, err := New(srv.URL+"/", "reading-token").Gather(context.Background(), Request{
		ID: "reading-x", Directive: "d", Queries: []string{"q"}, Scope: Scope{MaxDocs: 4, TimeWindowDays: 7}, Providers: []string{"tavily"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if tok != "reading-token" {
		t.Fatalf("token %q", tok)
	}
	if _, has := got["seeds"]; has || got["id"] != "reading-x" {
		t.Fatalf("body = %v", got)
	}
	d := res.Docs[0]
	if d.Source.URL != "https://a.example/x" || d.Source.Via != "wayback" || d.Weight != 0.81 || *d.Validity != 0.5 || res.Errors[0].Stage != "process" {
		t.Fatalf("res = %+v", res)
	}
}

func TestGatherHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"caller \"reading\" may not use provider \"x\""}`))
	}))
	defer srv.Close()
	_, err := New(srv.URL, "t").Gather(context.Background(), Request{ID: "i", Directive: "d", Seeds: []string{"https://a.example/"}})
	if err == nil || !strings.HasPrefix(err.Error(), "forager HTTP 403: ") {
		t.Fatalf("err = %v", err)
	}
}
