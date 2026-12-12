package store

import (
	"strings"
	"testing"
	"time"
)

// Picks: what to read next. Never-opened queue items with a web
// address; today's before older ones; the best score first; and one
// per interest before a second from any.

var picksNow = time.Date(2026, 11, 22, 7, 0, 0, 0, time.UTC)

func pick(name, interest string, score float64, age time.Duration) Item {
	return Item{
		Folder: Queue, Name: name + ".md", Title: name, URL: "https://example.org/" + name,
		Interest: interest, Score: score, AddedAt: picksNow.Add(-age),
	}
}

func names(items []Item) string {
	var out []string
	for _, it := range items {
		out = append(out, strings.TrimSuffix(it.Name, ".md"))
	}
	return strings.Join(out, " ")
}

func TestPicks_TodayFirstThenScore(t *testing.T) {
	queue := []Item{
		pick("old-ten", "Chess", 10, 72*time.Hour),
		pick("new-six", "Security", 6, 2*time.Hour),
		pick("new-nine", "Go", 9, 3*time.Hour),
		pick("old-eight", "Maps", 8, 48*time.Hour),
	}
	if got := names(Picks(queue, picksNow, 3)); got != "new-nine new-six old-ten" {
		t.Fatalf("picks = %q", got)
	}
	if got := names(Picks(queue, picksNow, 10)); got != "new-nine new-six old-ten old-eight" {
		t.Fatalf("all = %q", got)
	}
}

func TestPicks_TiesGoToValidityThenTheNewer(t *testing.T) {
	a := pick("a", "A", 8, 2*time.Hour)
	b := pick("b", "B", 8, 3*time.Hour)
	b.Validity = 0.9
	c := pick("c", "C", 8, 1*time.Hour)
	if got := names(Picks([]Item{a, b, c}, picksNow, 3)); got != "b c a" {
		t.Fatalf("picks = %q", got)
	}
}

// The gather may add three items for one interest in a day. A list of
// three should not be all one topic while another topic has something.
func TestPicks_SpreadAcrossInterests(t *testing.T) {
	queue := []Item{
		pick("go-9", "Go", 9, time.Hour),
		pick("go-8", "Go", 8, time.Hour),
		pick("go-7", "go ", 7, time.Hour), // same interest, written differently
		pick("sec-5", "Security", 5, time.Hour),
		pick("old-chess", "Chess", 10, 72*time.Hour),
	}
	// Today's other topic comes before today's second Go item; an older
	// item waits until today's are used up.
	if got := names(Picks(queue, picksNow, 3)); got != "go-9 sec-5 go-8" {
		t.Fatalf("picks = %q", got)
	}
	if got := names(Picks(queue, picksNow, 2)); got != "go-9 sec-5" {
		t.Fatalf("two = %q", got)
	}
	// Older items spread too, against what is already picked.
	older := []Item{
		pick("go-new", "Go", 6, time.Hour),
		pick("go-old", "Go", 10, 72*time.Hour),
		pick("chess-old", "Chess", 7, 72*time.Hour),
	}
	if got := names(Picks(older, picksNow, 2)); got != "go-new chess-old" {
		t.Fatalf("older = %q", got)
	}
}

func TestPicks_SkipsOpenedAndWhatALinkWouldRefuse(t *testing.T) {
	opened := pick("opened", "Go", 10, time.Hour)
	opened.Opens = 1
	script := pick("script", "Go", 10, time.Hour)
	script.URL = "javascript:alert(1)"
	nohost := pick("nohost", "Go", 10, time.Hour)
	nohost.URL = "https:///x"
	empty := pick("empty", "Go", 10, time.Hour)
	empty.URL = ""
	good := pick("good", "Go", 1, 100*time.Hour)
	if got := names(Picks([]Item{opened, script, nohost, empty, good}, picksNow, 3)); got != "good" {
		t.Fatalf("picks = %q", got)
	}
}

func TestPicks_Bounds(t *testing.T) {
	queue := []Item{pick("a", "A", 5, time.Hour), pick("b", "B", 4, time.Hour)}
	for _, n := range []int{0, -1} {
		if got := Picks(queue, picksNow, n); len(got) != 0 {
			t.Fatalf("n=%d: %d picks", n, len(got))
		}
	}
	if got := Picks(nil, picksNow, 3); len(got) != 0 {
		t.Fatalf("empty queue: %d picks", len(got))
	}
	before := names(queue)
	Picks(queue, picksNow, 1)
	if names(queue) != before {
		t.Fatal("Picks reordered the caller's slice")
	}
}

func TestIsWebURL(t *testing.T) {
	for u, want := range map[string]bool{
		"https://example.org/a": true, "http://example.org": true,
		"": false, "/login": false, "javascript:alert(1)": false, "file:///etc/passwd": false,
		"ftp://example.org/x": false, "https:///nohost": false, "//example.org/x": false,
	} {
		if got := IsWebURL(u); got != want {
			t.Errorf("IsWebURL(%q) = %v, want %v", u, got, want)
		}
	}
}
