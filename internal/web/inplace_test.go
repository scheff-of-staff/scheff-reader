package web

// Actions update in place: the response carries the changed row plus
// out-of-band count updates, a failure stays on the card it came from,
// a gather reports itself when it finishes, and nothing asks the
// operator to reload.

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/scheff-of-staff/scheff-reader/internal/store"
)

func (e *env) htmx(target string, vals url.Values) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequest("POST", target, strings.NewReader(vals.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

func countsHeader(t *testing.T, rec *httptest.ResponseRecorder) map[string]int {
	t.Helper()
	var trig map[string]map[string]int
	if err := json.Unmarshal([]byte(rec.Header().Get("HX-Trigger")), &trig); err != nil {
		t.Fatalf("HX-Trigger %q: %v", rec.Header().Get("HX-Trigger"), err)
	}
	c, ok := trig["counts-changed"]
	if !ok {
		t.Fatalf("no counts-changed in HX-Trigger %q", rec.Header().Get("HX-Trigger"))
	}
	return c
}

func TestItemActionUpdatesCounts(t *testing.T) {
	e := newEnv(t)
	rec := e.htmx("/api/item", url.Values{"item_path": {"07_Reading/queue/2026-11-20-beta.md"}, "action": {"save"}})
	body := rec.Body.String()
	if !strings.Contains(body, `class="q-item q-gone"`) {
		t.Fatalf("want the collapsed row:\n%s", body)
	}
	queue, _ := e.st.List(store.Queue)
	saved, _ := e.st.List(store.Saved)
	newToday, older := 0, 0
	for _, it := range queue {
		if it.AddedAt.After(testNow.Add(-24 * 60 * 60 * 1e9)) {
			newToday++
		} else {
			older++
		}
	}
	counts := countsHeader(t, rec)
	for id, want := range map[string]int{"count-new": newToday, "count-queue": older, "saved-total": len(saved)} {
		if counts[id] != want {
			t.Errorf("#%s = %d, want %d", id, counts[id], want)
		}
	}
	if strings.Contains(body, "eload") {
		t.Errorf("response asks for a reload:\n%s", body)
	}
}

func TestItemAlreadyMovedIsNotAnError(t *testing.T) {
	e := newEnv(t)
	rec := e.htmx("/api/item", url.Values{"item_path": {"07_Reading/queue/2026-11-21-missing.md"}, "action": {"done"}})
	body := rec.Body.String()
	if rec.Header().Get("HX-Retarget") != "" || !strings.Contains(body, `class="q-item q-gone"`) ||
		!strings.Contains(body, "Already moved") {
		t.Errorf("a vanished item should just collapse, got %q:\n%s", rec.Header().Get("HX-Retarget"), body)
	}
}

func TestFailedActionsStayOnTheirRow(t *testing.T) {
	e := newEnv(t)
	for name, c := range map[string]struct {
		path string
		vals url.Values
	}{
		"unknown action": {"/api/item", url.Values{"item_path": {"07_Reading/queue/2026-11-20-beta.md"}, "action": {"bogus"}}},
		"bad item":       {"/api/item", url.Values{"item_path": {"../etc/passwd"}, "action": {"save"}}},
		"bad unsave":     {"/api/unsave", url.Values{"saved_path": {"07_Reading/queue/2026-11-20-beta.md"}}},
	} {
		rec := e.htmx(c.path, c.vals)
		if got := rec.Header().Get("HX-Retarget"); got != "find .q-status" {
			t.Errorf("%s: HX-Retarget = %q", name, got)
		}
		if got := rec.Header().Get("HX-Reswap"); got != "innerHTML" {
			t.Errorf("%s: HX-Reswap = %q", name, got)
		}
		if !strings.Contains(rec.Body.String(), "form-result err") {
			t.Errorf("%s: want an error message:\n%s", name, rec.Body.String())
		}
	}
}

func TestUnsaveUpdatesSavedTotal(t *testing.T) {
	e := newEnv(t)
	rec := e.htmx("/api/unsave", url.Values{"saved_path": {"07_Reading/saved/2026-11-05-gamma.md"}})
	saved, _ := e.st.List(store.Saved)
	if got := countsHeader(t, rec)["saved-total"]; got != len(saved) {
		t.Errorf("saved-total = %d, want %d", got, len(saved))
	}
}

func TestAddInterestAppendsItsChip(t *testing.T) {
	e := newEnv(t)
	rec := e.htmx("/api/interests-add", url.Values{"topic": {"Quantum sensing"}})
	body := rec.Body.String()
	if !strings.Contains(body, "form-result ok") {
		t.Fatalf("add failed:\n%s", body)
	}
	if !strings.Contains(body, `hx-swap-oob="beforeend:#interests-list"`) ||
		!strings.Contains(body, `data-topic="Quantum sensing"`) {
		t.Errorf("the new interest should be appended to the list:\n%s", body)
	}
	lines, _ := e.st.InterestLines()
	if got := countsHeader(t, rec)["interests-count"]; got != len(lines) {
		t.Errorf("interests-count = %d, want %d", got, len(lines))
	}
	// Adding it again changes nothing, so nothing is appended.
	again := e.htmx("/api/interests-add", url.Values{"topic": {"Quantum sensing"}}).Body.String()
	if strings.Contains(again, "#interests-list") {
		t.Errorf("a duplicate shouldn't add a second chip:\n%s", again)
	}
}

func TestQueuePageHasUpdateTargets(t *testing.T) {
	e := newEnv(t)
	page := e.do("GET", "/", nil, "").Body.String()
	for _, want := range []string{
		`id="count-new"`, `id="count-queue"`, `id="interests-list"`, `id="interests-count"`,
		`id="queue-lists"`, `class="q-status"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("queue page lacks %s", want)
		}
	}
}

func TestGatherNowReportsWhenDone(t *testing.T) {
	e, runner, gf := newGatherEnv(t, "")
	rec := e.htmx("/api/gather", url.Values{})
	body := rec.Body.String()
	if !strings.Contains(body, `hx-get="/api/gather-state"`) || strings.Contains(body, "efresh") {
		t.Fatalf("Gather now should poll for the result, not ask for a refresh:\n%s", body)
	}
	// While it runs, the state endpoint keeps polling.
	if s := e.do("GET", "/api/gather-state", nil, "").Body.String(); !strings.Contains(s, `hx-get="/api/gather-state"`) {
		t.Errorf("running: want another poll:\n%s", s)
	}
	gf.once.Do(func() { close(gf.release) })
	waitIdle(t, runner)
	s := e.do("GET", "/api/gather-state", nil, "").Body.String()
	if strings.Contains(s, `hx-get="/api/gather-state"`) {
		t.Errorf("finished: polling should stop:\n%s", s)
	}
	if !strings.Contains(s, `hx-select="#queue-lists"`) || !strings.Contains(s, `type="button"`) {
		t.Errorf("finished: want a button that shows the new lists in place:\n%s", s)
	}
	// The queue page shows the poller while a gather runs, too.
	if page := e.do("GET", "/", nil, "").Body.String(); strings.Contains(page, "refresh in a minute") {
		t.Errorf("queue page still asks for a refresh")
	}
}

func TestExpiredSessionSendsHtmxToLogin(t *testing.T) {
	e := newEnv(t)
	req := httptest.NewRequest("POST", "/api/item", strings.NewReader("item_path=x&action=save"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	if got := rec.Header().Get("HX-Redirect"); !strings.HasPrefix(got, "/login") {
		t.Errorf("HX-Redirect = %q, want the login page", got)
	}
}

// A tap before htmx has loaded submits the form natively; that must
// still do the action and come back to the page, not show a fragment.
func TestNativeFormSubmitComesBackToThePage(t *testing.T) {
	e := newEnv(t)
	req := httptest.NewRequest("POST", "/api/item", strings.NewReader("item_path=07_Reading/queue/2026-11-20-beta.md&action=done"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Sec-Fetch-Mode", "navigate")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Errorf("got %d → %q", rec.Code, rec.Header().Get("Location"))
	}
	if e.exists("07_Reading/queue/2026-11-20-beta.md") {
		t.Errorf("the action didn't happen")
	}
}

func TestPagesWithHtmxLoadItAndPost(t *testing.T) {
	names, _ := fs.Glob(templateFiles, "templates/*.html")
	formOpen := regexp.MustCompile(`<form[^>]*hx-post="([^"]+)"[^>]*>`)
	for _, name := range names {
		b, _ := fs.ReadFile(templateFiles, name)
		s := string(b)
		if regexp.MustCompile(`hx-(get|post)=`).MatchString(s) && !strings.Contains(s, "/static/htmx.min.js") {
			t.Errorf("%s uses htmx attributes but never loads htmx", name)
		}
		for _, m := range formOpen.FindAllStringSubmatch(s, -1) {
			if !strings.Contains(m[0], `method="post"`) || !strings.Contains(m[0], `action="`+m[1]+`"`) {
				t.Errorf("%s: form for %s has no method/action fallback: %s", name, m[1], m[0])
			}
		}
	}
}

// A <form> inside a <p> is invalid HTML: the browser closes the
// paragraph and moves the form out of place (Gather now ended up
// outside its slot, unstyled).
func TestNoFormInsideAParagraph(t *testing.T) {
	names, _ := fs.Glob(templateFiles, "templates/*.html")
	open := regexp.MustCompile(`<p[ >]`)
	for _, name := range names {
		b, _ := fs.ReadFile(templateFiles, name)
		s := string(b)
		for _, loc := range open.FindAllStringIndex(s, -1) {
			end := strings.Index(s[loc[0]:], "</p>")
			if end < 0 {
				continue
			}
			if strings.Contains(s[loc[0]:loc[0]+end], "<form") {
				t.Errorf("%s: a <form> inside the <p> at byte %d", name, loc[0])
			}
		}
	}
}
