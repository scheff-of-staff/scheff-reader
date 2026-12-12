package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// A source link opens in a new tab, and the open is recorded there. The
// queue page you come back to must say so without a reload: the page
// asks for the row again (GET /api/item-row) and swaps it in.

func rowURL(itemPath string) string {
	return "/api/item-row?item_path=" + url.QueryEscape(itemPath)
}

func TestItemRow_ShowsTheOpenWithoutAReload(t *testing.T) {
	e := newEnv(t)
	rec := e.do("GET", rowURL(betaFile), nil, "")
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.HasPrefix(strings.TrimSpace(body), `<li class="q-item" data-path="`+betaFile+`"`) {
		t.Fatalf("row: status %d: %s", rec.Code, body)
	}
	if strings.Contains(body, "<html") || strings.Count(body, `class="q-item"`) != 1 {
		t.Fatalf("not one row: %s", body)
	}
	if strings.Contains(body, `class="q-added q-opened"`) {
		t.Fatal("marked opened before any open")
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}
	link := e.goLink("/", betaURL)
	if !strings.Contains(body, `href="`+strings.ReplaceAll(link, "&", "&amp;")+`"`) {
		t.Fatalf("the row lost its tracked link: %s", body)
	}
	if rec := e.anon("GET", link); rec.Code != http.StatusFound {
		t.Fatalf("open: %d", rec.Code)
	}
	after := e.do("GET", rowURL(betaFile), nil, "").Body.String()
	if strings.Count(after, `class="q-added q-opened"`) != 1 || !strings.Contains(after, "opened just now") {
		t.Fatalf("the row doesn't show the open: %s", after)
	}
	// The row keeps its actions, so it still works after the swap.
	for _, want := range []string{`hx-post="/api/item"`, `value="save"`, `value="done"`, `value="discard"`} {
		if !strings.Contains(after, want) {
			t.Errorf("row lacks %s", want)
		}
	}
}

// Only a queue item has a row to refresh. Anything else answers with
// an error status, which the page ignores (the row stays as it is).
func TestItemRow_Refusals(t *testing.T) {
	e := newEnv(t)
	for name, p := range map[string]string{
		"saved":      "07_Reading/saved/2026-11-05-gamma.md",
		"missing":    "07_Reading/queue/2026-11-20-nothing.md",
		"traversal":  "07_Reading/queue/../saved/2026-11-05-gamma.md",
		"elsewhere":  "06_Reference/interests.md",
		"empty":      "",
		"not a path": "beta",
	} {
		rec := e.do("GET", rowURL(p), nil, "")
		if rec.Code != http.StatusNotFound && rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d", name, rec.Code)
		}
		if strings.Contains(rec.Body.String(), "q-item") {
			t.Errorf("%s: a row came back", name)
		}
	}
	if rec := e.anon("GET", rowURL(betaFile)); rec.Code != http.StatusUnauthorized || strings.Contains(rec.Body.String(), "q-item") {
		t.Errorf("no session: status %d", rec.Code)
	}
	if rec := e.do("POST", rowURL(betaFile), nil, ""); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: status %d", rec.Code)
	}
}

// The queue page wires it: a followed link asks for its row again,
// shortly after the click and when the tab is looked at again.
func TestQueuePage_RefreshesARowAfterItsLinkIsFollowed(t *testing.T) {
	e := newEnv(t)
	body := e.do("GET", "/", nil, "").Body.String()
	for _, want := range []string{"/api/item-row?item_path=", "visibilitychange", "'click'", "'auxclick'", "a.q-title"} {
		if !strings.Contains(body, want) {
			t.Errorf("the queue page lacks %q", want)
		}
	}
}
