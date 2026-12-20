package web

import (
	"net/http"
	"strings"
	"testing"
)

// An opened item is marked on its row, and "Hide opened" above the
// lists folds the opened rows away. The choice is the browser's (kept
// in localStorage), so the page carries the switch, the rule and the
// script; the server marks the rows and counts them.

func TestQueuePage_OpenedRowsAreMarkedAndCanBeHidden(t *testing.T) {
	e := newEnv(t)
	page := e.do("GET", "/", nil, "").Body.String()
	for _, want := range []string{
		`<input type="checkbox" id="hide-opened"`,
		`id="count-opened">0<`,
		`body.hide-opened li.q-item.opened { display: none; }`,
		`'reader.hideOpened'`,
		`class="reading-empty q-all-opened"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the queue page lacks %s", want)
		}
	}
	if strings.Contains(page, `class="q-item opened"`) {
		t.Fatal("a row is marked opened before any open")
	}

	if rec := e.anon("GET", e.goLink("/", betaURL)); rec.Code != http.StatusFound {
		t.Fatalf("open: %d", rec.Code)
	}
	page = e.do("GET", "/", nil, "").Body.String()
	if !strings.Contains(page, `<li class="q-item opened" data-path="`+betaFile+`"`) {
		t.Errorf("the opened item's row isn't marked opened")
	}
	if strings.Count(page, `class="q-item opened"`) != 1 || !strings.Contains(page, `id="count-opened">1<`) {
		t.Errorf("one open should mark one row and count one")
	}
	// The row the page asks for after a click carries the mark too, so
	// a row folds away as soon as its open is recorded.
	row := e.do("GET", rowURL(betaFile), nil, "").Body.String()
	if !strings.HasPrefix(strings.TrimSpace(row), `<li class="q-item opened" data-path="`+betaFile+`"`) {
		t.Errorf("the refreshed row isn't marked opened:\n%s", row)
	}
	if !strings.Contains(row, `class="q-added q-opened"`) || !strings.Contains(row, "opened just now") {
		t.Errorf("the refreshed row doesn't say when it was opened:\n%s", row)
	}
}
