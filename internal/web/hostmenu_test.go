package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/scheff-of-staff/scheff-reader/internal/store"
)

const testHostMenu = "Dashboard=https://hub.example/ | Inbox=https://hub.example/inbox | Reading= | Projects=https://hub.example/projects | Chat ↗=https://chat.example/"

// newHostEnv is newEnv for a reader that sits inside a host's menu.
func newHostEnv(t *testing.T, name, menu string) *env {
	t.Helper()
	items, err := ParseHostMenu(menu)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	copyTree(t, "../store/testdata/parity/base", root)
	st := store.New(root)
	st.Now = func() time.Time { return testNow }
	h, err := New(Config{Store: st, Token: testToken, HomeURL: "https://hub.example/", HostName: name, HostMenu: items,
		Now: func() time.Time { return testNow }})
	if err != nil {
		t.Fatal(err)
	}
	return &env{t: t, root: root, st: st, h: h}
}

func TestParseHostMenu(t *testing.T) {
	got, err := ParseHostMenu(testHostMenu)
	if err != nil {
		t.Fatal(err)
	}
	want := []MenuItem{
		{Label: "Dashboard", Href: "https://hub.example/"},
		{Label: "Inbox", Href: "https://hub.example/inbox"},
		{Label: "Reading", Href: "/", Self: true},
		{Label: "Projects", Href: "https://hub.example/projects"},
		{Label: "Chat ↗", Href: "https://chat.example/"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d items, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("item %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestParseHostMenu_AnAddressMayHoldAnEqualsSign(t *testing.T) {
	got, err := ParseHostMenu("Reading= | Project=https://hub.example/project?slug=a&tab=b")
	if err != nil {
		t.Fatal(err)
	}
	if got[1].Href != "https://hub.example/project?slug=a&tab=b" {
		t.Fatalf("href = %q", got[1].Href)
	}
}

func TestParseHostMenu_UnsetIsNoMenu(t *testing.T) {
	for _, spec := range []string{"", "   ", " | "} {
		got, err := ParseHostMenu(spec)
		if err != nil || got != nil {
			t.Errorf("ParseHostMenu(%q) = %+v, %v; want no menu and no error", spec, got, err)
		}
	}
}

func TestParseHostMenu_Refusals(t *testing.T) {
	many := "Reading="
	for i := 0; i < 12; i++ {
		many += " | Page=https://hub.example/p"
	}
	cases := map[string]string{
		"no entry for the reader":      "Dashboard=https://hub.example/ | Inbox=https://hub.example/inbox",
		"two entries for the reader":   "Reading= | Queue=",
		"an address without a host":    "Reading= | Inbox=/inbox",
		"a script address":             "Reading= | Inbox=javascript:alert(1)",
		"a data address":               "Reading= | Inbox=data:text/html,x",
		"an entry without an equals":   "Reading= | Inbox",
		"an entry without a label":     "Reading= | =https://hub.example/",
		"too many entries":             many,
		"a label that is too long":     "Reading= | " + strings.Repeat("x", 33) + "=https://hub.example/",
		"a label with a control sign":  "Reading= | In\x07box=https://hub.example/",
		"an address with white space":  "Reading= | Inbox=https://hub.example/in box",
		"an address with a credential": "Reading= | Inbox=https://user:pw@hub.example/",
	}
	for name, spec := range cases {
		if got, err := ParseHostMenu(spec); err == nil {
			t.Errorf("%s: accepted as %+v", name, got)
		}
	}
}

func TestNew_RefusesAMenuItDidNotParse(t *testing.T) {
	st := store.New(t.TempDir())
	for name, cfg := range map[string]Config{
		"a script address":         {Store: st, Token: testToken, HostMenu: []MenuItem{{Label: "Reading", Href: "/", Self: true}, {Label: "x", Href: "javascript:alert(1)"}}},
		"no entry for the reader":  {Store: st, Token: testToken, HostMenu: []MenuItem{{Label: "x", Href: "https://hub.example/"}}},
		"a name with a line break": {Store: st, Token: testToken, HostName: "Hub\nName"},
		"a name that is too long":  {Store: st, Token: testToken, HostName: strings.Repeat("x", 61)},
	} {
		if _, err := New(cfg); err == nil {
			t.Errorf("%s: New accepted it", name)
		}
	}
}

// With a host menu the dark band is the host's: its name, its menu,
// the reader's entry marked as the current one. The reader's own
// pages and Sign out move to a second row.
func TestHostMenu_TheQueuePageWearsTheHostsMenu(t *testing.T) {
	e := newHostEnv(t, "Example Hub", testHostMenu)
	rec := e.do("GET", "/", nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`<title>Reading — Example Hub</title>`,
		`<h1>Example Hub</h1>`,
		`<nav aria-label="Example Hub">`,
		`<a href="https://hub.example/">Dashboard</a>`,
		`<a href="https://hub.example/inbox">Inbox</a>`,
		`<a href="/" class="current">Reading</a>`,
		`<a href="https://hub.example/projects">Projects</a>`,
		`<a href="https://chat.example/">Chat ↗</a>`,
		`<nav class="subnav" aria-label="Reading">`,
		`<a href="/" class="current" aria-current="page">Queue</a>`,
		`<a href="/saved">Saved</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %s", want)
		}
	}
	// The host's entries keep their order.
	last := -1
	for _, label := range []string{">Dashboard<", ">Inbox<", ">Reading<", ">Projects<", ">Chat ↗<"} {
		i := strings.Index(body, label)
		if i <= last {
			t.Fatalf("%s is out of order", label)
		}
		last = i
	}
	// The second row comes after the band, before the page.
	if band, sub, main := strings.Index(body, "</header>"), strings.Index(body, `class="subnav"`), strings.Index(body, "<main>"); !(band < sub && sub < main) {
		t.Fatalf("order: header end %d, second row %d, main %d", band, sub, main)
	}
	if n := strings.Count(body, `action="/logout"`); n != 1 {
		t.Errorf("Sign out appears %d times, want once", n)
	}
	for _, gone := range []string{"Scheff ↗", "<h1>Scheff Reader</h1>"} {
		if strings.Contains(body, gone) {
			t.Errorf("page still has %s", gone)
		}
	}
}

func TestHostMenu_TheSavedPageMarksSaved(t *testing.T) {
	e := newHostEnv(t, "Example Hub", testHostMenu)
	body := e.do("GET", "/saved", nil, "").Body.String()
	for _, want := range []string{
		`<title>Saved — Example Hub</title>`,
		`<a href="/" class="current">Reading</a>`,
		`<a href="/">Queue</a>`,
		`<a href="/saved" class="current" aria-current="page">Saved</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %s", want)
		}
	}
}

// A menu without a name keeps the reader's own name over it.
func TestHostMenu_WithoutANameTheReadersNameStays(t *testing.T) {
	e := newHostEnv(t, "", testHostMenu)
	body := e.do("GET", "/", nil, "").Body.String()
	for _, want := range []string{`<h1>Scheff Reader</h1>`, `<title>Reading — Scheff Reader</title>`, `<nav aria-label="Scheff Reader">`} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %s", want)
		}
	}
}

func TestHostMenu_NamesAndLabelsAreEscaped(t *testing.T) {
	e := newHostEnv(t, `Hub <script>x</script>`, `<b>Read</b>= | "Inbox"=https://hub.example/inbox?a=1&b=2`)
	body := e.do("GET", "/", nil, "").Body.String()
	for _, bad := range []string{"<script>x</script>", "<b>Read</b>"} {
		if strings.Contains(body, bad) {
			t.Errorf("page carries %s unescaped", bad)
		}
	}
	if !strings.Contains(body, `&lt;b&gt;Read&lt;/b&gt;`) {
		t.Error("the reader's label is missing")
	}
}

// No menu set: the header is the reader's own, as it was.
func TestHostMenu_WithoutOneTheHeaderIsTheReadersOwn(t *testing.T) {
	e := newEnv(t)
	for target, current := range map[string]string{
		"/":      `<a href="/" class="current">Queue</a>`,
		"/saved": `<a href="/saved" class="current">Saved</a>`,
	} {
		body := e.do("GET", target, nil, "").Body.String()
		for _, want := range []string{
			`<h1>Scheff Reader</h1>`,
			current,
			`<a href="https://dash.example/" class="nav-external" title="Back to the Scheff of Staff dashboard">Scheff ↗</a>`,
			`<form method="post" action="/logout" class="signout"><button type="submit">Sign out</button></form>`,
			`— Scheff Reader</title>`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("%s lacks %s", target, want)
			}
		}
		if strings.Contains(body, `class="subnav"`) {
			t.Errorf("%s has a second row without a host menu", target)
		}
	}
}

// The sign-in page is the reader's own door: no menu, and nothing of
// the host's addresses, whether or not a menu is set.
func TestHostMenu_TheSignInPageHasNoMenu(t *testing.T) {
	e := newHostEnv(t, "Example Hub", testHostMenu)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, httptest.NewRequest("GET", "/login", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, gone := range []string{"hub.example", `class="subnav"`} {
		if strings.Contains(body, gone) {
			t.Errorf("sign-in page carries %s", gone)
		}
	}
}
