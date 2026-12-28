package usage

import (
	"context"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestReadingTags(t *testing.T) {
	for _, tc := range []struct {
		name string
		got  Labels
		want []string
	}{
		{"classify", Reading(StageClassify), []string{"service:reader", "kind:reading", "stage:classify"}},
		{"newsletter", Reading(StageNewsletter), []string{"service:reader", "kind:reading", "stage:newsletter"}},
		{"no stage", Reading(""), []string{"service:reader", "kind:reading"}},
	} {
		if !slices.Equal(tc.got.Tags, tc.want) {
			t.Errorf("%s: tags %v, want %v", tc.name, tc.got.Tags, tc.want)
		}
		if tc.got.Session != "" {
			t.Errorf("%s: session %q, want none", tc.name, tc.got.Session)
		}
	}
	if StageClassify != "classify" || StageNewsletter != "newsletter" {
		t.Errorf("stages %q %q", StageClassify, StageNewsletter)
	}
}

func TestGatherLabelsARun(t *testing.T) {
	start := time.Date(2026, 12, 27, 5, 4, 3, 999, time.FixedZone("x", -5*3600))
	got := Gather(start)
	if want := []string{"service:reader", "kind:reading"}; !slices.Equal(got.Tags, want) {
		t.Errorf("tags %v, want %v", got.Tags, want)
	}
	// The run id is the start in UTC, to the second: the contract's
	// <kind>/<slug>/<run>, with "gather" as the slug.
	if got.Session != "reading/gather/20261227T100403Z" {
		t.Errorf("session %q", got.Session)
	}
	if c := got.Clean(); c.Session != got.Session || len(c.Tags) != 2 {
		t.Errorf("a gather's own labels don't survive Clean: %+v", c)
	}
}

func TestTheContextCarriesLabels(t *testing.T) {
	if l := From(context.Background()); l.Tags != nil || l.Session != "" {
		t.Fatalf("labels from a bare context: %+v", l)
	}
	in := Labels{Tags: []string{"service:reader", "kind:reading"}, Session: "reading/gather/20261227T100000Z"}
	got := From(With(context.Background(), in))
	if !slices.Equal(got.Tags, in.Tags) || got.Session != in.Session {
		t.Fatalf("labels %+v, want %+v", got, in)
	}
}

func TestWithStageReplacesTheStage(t *testing.T) {
	base := With(context.Background(), Reading(StageNewsletter))
	next := WithStage(base, StageClassify)
	if got, want := From(next).Tags, []string{"service:reader", "kind:reading", "stage:classify"}; !slices.Equal(got, want) {
		t.Errorf("tags %v, want %v", got, want)
	}
	if got := From(base).Tags; got[len(got)-1] != "stage:newsletter" || len(got) != 3 {
		t.Errorf("WithStage changed the labels it started from: %v", got)
	}
	run := With(context.Background(), Gather(time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)))
	got := From(WithStage(run, StageClassify))
	if want := []string{"service:reader", "kind:reading", "stage:classify"}; !slices.Equal(got.Tags, want) {
		t.Errorf("tags %v, want %v", got.Tags, want)
	}
	if got.Session != "reading/gather/20261227T100000Z" {
		t.Errorf("session %q lost", got.Session)
	}
	if l := From(run); len(l.Tags) != 2 {
		t.Errorf("WithStage changed the run's labels: %v", l.Tags)
	}
}

func TestCleanKeepsWhatAHeaderCarries(t *testing.T) {
	in := Labels{
		Tags: []string{
			"service:reader",
			"Kind:reading",                    // upper-case key
			"stage:a b",                       // a space
			"stage:x,y",                       // a comma would split the header
			"kind:" + strings.Repeat("v", 65), // value too long
			strings.Repeat("k", 33) + ":v",    // key too long
			"",                                // empty
			"nocolon",                         // no key
			"stage:",                          // no value
			"kind:reading",
			"service:reader", // a repeat
			"stage:ünïcode",
		},
		Session: "reading/gather run/1",
	}
	got := in.Clean()
	if want := []string{"service:reader", "kind:reading"}; !slices.Equal(got.Tags, want) {
		t.Errorf("tags %v, want %v", got.Tags, want)
	}
	if got.Session != "" {
		t.Errorf("session %q kept", got.Session)
	}
	if len(in.Tags) != 12 || in.Tags[1] != "Kind:reading" {
		t.Errorf("Clean changed its input: %v", in.Tags)
	}
	ok := Labels{Tags: []string{"stage:classify", "project:my_piece.v2/x"}, Session: "reading/gather/20261227T100000Z"}.Clean()
	if len(ok.Tags) != 2 || ok.Session != "reading/gather/20261227T100000Z" {
		t.Errorf("valid labels dropped: %+v", ok)
	}
	if got := (Labels{Session: strings.Repeat("s", 129)}).Clean().Session; got != "" {
		t.Errorf("a 129-character session kept")
	}
	if got := (Labels{Session: strings.Repeat("s", 128)}).Clean().Session; len(got) != 128 {
		t.Errorf("a 128-character session dropped")
	}
	var many []string
	for i := range 20 {
		many = append(many, "stage:s"+strconv.Itoa(i))
	}
	capped := Labels{Tags: many}.Clean()
	if len(capped.Tags) != MaxTags || MaxTags != 16 || capped.Tags[15] != "stage:s15" {
		t.Errorf("cap: %d tags, last %q", len(capped.Tags), capped.Tags[len(capped.Tags)-1])
	}
	if got := (Labels{}).Clean(); got.Tags != nil || got.Session != "" {
		t.Errorf("empty labels cleaned to %+v", got)
	}
}

func TestSetHeaders(t *testing.T) {
	bare := httptest.NewRequest("POST", "/v1/chat/completions", nil)
	SetHeaders(context.Background(), bare)
	if _, ok := bare.Header["X-Litellm-Tags"]; ok {
		t.Error("tags header without labels")
	}
	if _, ok := bare.Header["X-Litellm-Session-Id"]; ok {
		t.Error("session header without labels")
	}

	r := httptest.NewRequest("POST", "/v1/chat/completions", nil)
	ctx := With(context.Background(), Labels{
		Tags:    []string{"service:reader", "kind:reading", "bad tag", "stage:classify"},
		Session: "reading/gather/20261227T100000Z",
	})
	SetHeaders(ctx, r)
	if got := r.Header.Get("x-litellm-tags"); got != "service:reader,kind:reading,stage:classify" {
		t.Errorf("tags header %q", got)
	}
	if got := r.Header.Get("x-litellm-session-id"); got != "reading/gather/20261227T100000Z" {
		t.Errorf("session header %q", got)
	}

	junk := httptest.NewRequest("POST", "/v1/chat/completions", nil)
	SetHeaders(With(context.Background(), Labels{Tags: []string{"Bad:tag"}, Session: "no spaces allowed"}), junk)
	if len(junk.Header.Values("x-litellm-tags")) != 0 || len(junk.Header.Values("x-litellm-session-id")) != 0 {
		t.Errorf("headers from invalid labels: %v", junk.Header)
	}
}
