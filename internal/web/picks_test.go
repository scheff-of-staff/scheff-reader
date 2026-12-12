package web

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/scheff-of-staff/scheff-reader/internal/store"
)

// GET /api/v1/picks: what to read next, for the host's dashboard. It
// has its own token, which reads this one list and opens nothing else.

const testPicksToken = "picks-token-0123456789abcdef"

func newPicksEnv(t *testing.T) *env {
	t.Helper()
	root := t.TempDir()
	copyTree(t, "../store/testdata/parity/base", root)
	st := store.New(root)
	st.Now = func() time.Time { return testNow }
	h, err := New(Config{Store: st, Token: testToken, APIToken: testAPIToken, PicksToken: testPicksToken,
		Now: func() time.Time { return testNow }})
	if err != nil {
		t.Fatal(err)
	}
	return &env{t: t, root: root, st: st, h: h}
}

type picksBody struct {
	GeneratedAt string `json:"generated_at"`
	Queue       int    `json:"queue"`
	Unopened    int    `json:"unopened"`
	Picks       []struct {
		Title    string `json:"title"`
		Path     string `json:"path"`
		URL      string `json:"url"`
		Source   string `json:"source"`
		Interest string `json:"interest"`
		Score    int    `json:"score"`
		Summary  string `json:"summary"`
		AddedAt  string `json:"added_at"`
		New      bool   `json:"new"`
	} `json:"picks"`
}

func (e *env) picks(target string) picksBody {
	e.t.Helper()
	rec := apiReq(e, "GET", target, testPicksToken)
	if rec.Code != http.StatusOK {
		e.t.Fatalf("%s: status %d: %s", target, rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		e.t.Fatalf("Cache-Control = %q", got)
	}
	var out picksBody
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		e.t.Fatalf("%s: %v: %s", target, err, rec.Body.String())
	}
	return out
}

func (e *env) addQueueItem(name, url, interest string, score int, added string) {
	e.t.Helper()
	content := "---\nkind: reading-item\nurl: \"" + url + "\"\ntitle: \"" + name + "\"\nsource: web\ninterest: \"" + interest +
		"\"\nscore: " + strconv.Itoa(score) + "\nadded_at: " + added + "\n---\n\n## " + name + "\n\nWhy " + name + " matters.\n"
	if err := os.WriteFile(filepath.Join(e.root, "07_Reading/queue/"+name+".md"), []byte(content), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func TestPicks_TheListAndItsLinks(t *testing.T) {
	e := newPicksEnv(t)
	e.addQueueItem("2026-11-21-fresh", "https://example.org/fresh", "Maps", 4, "2026-11-21T06:30:00.000Z")
	out := e.picks("/api/v1/picks")
	if out.Queue != 4 || out.Unopened != 4 || out.GeneratedAt != "2026-11-22T00:00:00.000Z" {
		t.Fatalf("counts: %+v", out)
	}
	if len(out.Picks) != 3 {
		t.Fatalf("picks = %d, want the default 3", len(out.Picks))
	}
	// Today's two lead (the fixture's gamma was added on the 21st too),
	// best score first, although an older item scores higher than both.
	first, second, third := out.Picks[0], out.Picks[1], out.Picks[2]
	if first.URL != "https://example.org/gamma-queue" || !first.New || first.Score != 7 {
		t.Fatalf("first = %+v", first)
	}
	if second.URL != "https://example.org/fresh" || !second.New || second.Interest != "Maps" || second.Score != 4 ||
		second.Source != "web" || second.AddedAt != "2026-11-21T06:30:00.000Z" || !strings.Contains(second.Summary, "Why 2026-11-21-fresh matters") {
		t.Fatalf("second = %+v", second)
	}
	if third.URL != betaURL || third.New || third.Title != `Beta "quoted"` || third.Score != 9 || third.Interest != "Security" {
		t.Fatalf("third = %+v", third)
	}
	link := regexp.MustCompile(`^/go/[0-9a-f]{16}\?t=[A-Za-z0-9_-]{22}$`)
	for _, p := range out.Picks {
		if !link.MatchString(p.Path) {
			t.Fatalf("path = %q", p.Path)
		}
	}
	// The path is the tracked link: followed with no credentials, it
	// counts the open and forwards to the article.
	rec := e.anon("GET", third.Path)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != betaURL {
		t.Fatalf("following a pick: status %d, Location %q", rec.Code, rec.Header().Get("Location"))
	}
	// An opened item leaves the list and the next one comes up.
	after := e.picks("/api/v1/picks")
	if after.Unopened != 3 || after.Queue != 4 {
		t.Fatalf("after an open: %+v", after)
	}
	for _, p := range after.Picks {
		if p.URL == betaURL {
			t.Fatal("an opened item is still a pick")
		}
	}
	if len(after.Picks) != 3 {
		t.Fatalf("after an open: %d picks", len(after.Picks))
	}
}

func TestPicks_HowMany(t *testing.T) {
	e := newPicksEnv(t)
	if got := len(e.picks("/api/v1/picks?n=1").Picks); got != 1 {
		t.Fatalf("n=1: %d", got)
	}
	if got := len(e.picks("/api/v1/picks?n=20").Picks); got != 3 {
		t.Fatalf("n=20 of a queue of 3: %d", got)
	}
	for _, bad := range []string{"0", "-1", "21", "abc", "1.5", ""} {
		if rec := apiReq(e, "GET", "/api/v1/picks?n="+bad, testPicksToken); rec.Code != http.StatusBadRequest {
			t.Errorf("n=%q: status %d", bad, rec.Code)
		}
	}
}

// An empty list is an answer ("caught up"), not an error.
func TestPicks_NothingLeft(t *testing.T) {
	e := newPicksEnv(t)
	for _, u := range []string{betaURL, "https://example.org/alpha", "https://example.org/gamma-queue"} {
		if rec := e.anon("GET", e.goLink("/", u)); rec.Code != http.StatusFound {
			t.Fatalf("open %s: %d", u, rec.Code)
		}
	}
	rec := apiReq(e, "GET", "/api/v1/picks", testPicksToken)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"picks":[]`) {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if out := e.picks("/api/v1/picks"); out.Queue != 3 || out.Unopened != 0 {
		t.Fatalf("counts: %+v", out)
	}
}

func TestPicks_OnlyItsOwnToken(t *testing.T) {
	e := newPicksEnv(t)
	for name, token := range map[string]string{"no token": "", "sign-in token": testToken, "API token": testAPIToken, "wrong": "x"} {
		if rec := apiReq(e, "GET", "/api/v1/picks", token); rec.Code != http.StatusUnauthorized || strings.Contains(rec.Body.String(), "example.org") {
			t.Errorf("%s: status %d", name, rec.Code)
		}
	}
	// A signed-in browser is not the dashboard either.
	if rec := e.do("GET", "/api/v1/picks", nil, ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("session: status %d", rec.Code)
	}
	if rec := apiReq(e, "POST", "/api/v1/picks", testPicksToken); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: status %d", rec.Code)
	}
}

func TestPicks_TokenOpensNothingElse(t *testing.T) {
	e := newPicksEnv(t)
	before := e.file(betaFile)
	for _, c := range []struct{ method, target string }{
		{"GET", "/"}, {"GET", "/saved"}, {"GET", "/api/gather-state"}, {"GET", "/api/v1/gather/status"},
		{"POST", "/api/v1/gather"}, {"POST", "/api/v1/saved"}, {"POST", "/api/item"}, {"POST", "/api/gather"},
		{"GET", "/api/v1/picks/"}, {"GET", "/api/v1/picks/x"},
	} {
		rec := apiReq(e, c.method, c.target, testPicksToken)
		if rec.Code != http.StatusUnauthorized || strings.Contains(rec.Body.String(), "example.org") {
			t.Errorf("%s %s with the picks token: status %d", c.method, c.target, rec.Code)
		}
	}
	if e.file(betaFile) != before {
		t.Fatal("the picks token changed an item")
	}
}

func TestPicks_OffWithoutItsToken(t *testing.T) {
	e := newEnv(t) // no picks token
	if rec := e.do("GET", "/api/v1/picks", nil, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("status %d", rec.Code)
	}
}

func TestPicks_TokenValidation(t *testing.T) {
	st := store.New(t.TempDir())
	const intake = "intake-token-0123456789"
	for name, tok := range map[string]string{"short": "short", "sign-in": testToken, "API": testAPIToken, "intake": intake} {
		if _, err := New(Config{Store: st, Token: testToken, APIToken: testAPIToken, IntakeToken: intake, PicksToken: tok}); err == nil {
			t.Errorf("a picks token that is %s was accepted", name)
		}
	}
	if _, err := New(Config{Store: st, Token: testToken, APIToken: testAPIToken, IntakeToken: intake, PicksToken: testPicksToken}); err != nil {
		t.Fatal(err)
	}
}
