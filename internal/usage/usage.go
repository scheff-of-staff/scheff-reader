// Package usage labels the reader's model calls, so the gateway's spend
// log can be read per run and per stage (Scheff contracts §5, "Usage
// labels").
//
// Labels ride the context from a gather run or a newsletter batch to the
// model client and the forager client, which send them on: to the
// gateway as the headers x-litellm-tags and x-litellm-session-id, to
// forager as a gather request's tags and session. They hold fixed words
// and a run id, never an interest, a title or text, and the model never
// sees them.
package usage

import (
	"context"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
)

// The vocabulary the reader uses.
const (
	Service         = "reader"
	Kind            = "reading"
	StageClassify   = "classify"   // sorting feed items against the interests
	StageNewsletter = "newsletter" // pulling stories out of a newsletter
	// MaxTags caps the tags on one call, as forager does.
	MaxTags = 16
)

// runIDLayout is a run's id: the UTC time it started, to the second.
const runIDLayout = "20060102T150405Z"

// A tag is `key:value` with a lower-case key and a value of letters,
// digits, dots, underscores, slashes and hyphens; a session is a
// path-like string of the same characters. Both become HTTP header
// values, so nothing a header can't carry gets in.
var (
	tagRe     = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}:[A-Za-z0-9._/-]{1,64}$`)
	sessionRe = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,128}$`)
)

// Labels are a call's tags and, for a call that is part of a run, the
// run's session.
type Labels struct {
	Tags    []string
	Session string
}

// Reading labels a reading call. An empty stage leaves the stage out
// (forager names its own).
func Reading(stage string) Labels {
	t := []string{"service:" + Service, "kind:" + Kind}
	if stage != "" {
		t = append(t, "stage:"+stage)
	}
	return Labels{Tags: t}
}

// Gather labels the calls of the gather run that started at start, all
// under one session: reading/gather/<run>.
func Gather(start time.Time) Labels {
	l := Reading("")
	l.Session = Kind + "/gather/" + start.UTC().Format(runIDLayout)
	return l
}

type labelsKey struct{}

// With returns ctx carrying l, in place of any labels it carried.
func With(ctx context.Context, l Labels) context.Context {
	return context.WithValue(ctx, labelsKey{}, l)
}

// From returns the labels ctx carries, or none.
func From(ctx context.Context) Labels {
	l, _ := ctx.Value(labelsKey{}).(Labels)
	return l
}

// WithStage returns ctx whose labels carry stage as their one stage
// tag. The labels ctx itself carries are left as they were.
func WithStage(ctx context.Context, stage string) context.Context {
	l := From(ctx)
	t := make([]string, 0, len(l.Tags)+1)
	for _, tag := range l.Tags {
		if !strings.HasPrefix(tag, "stage:") {
			t = append(t, tag)
		}
	}
	l.Tags = append(t, "stage:"+stage)
	return With(ctx, l)
}

// Clean returns the labels a header or a gather request can carry: the
// valid tags, each once, at most MaxTags of them, and the session if it
// is valid. l itself is left as it was.
func (l Labels) Clean() Labels {
	var out Labels
	for _, t := range l.Tags {
		if len(out.Tags) == MaxTags {
			break
		}
		if tagRe.MatchString(t) && !slices.Contains(out.Tags, t) {
			out.Tags = append(out.Tags, t)
		}
	}
	if sessionRe.MatchString(l.Session) {
		out.Session = l.Session
	}
	return out
}

// SetHeaders adds the gateway's label headers for ctx's labels to r.
func SetHeaders(ctx context.Context, r *http.Request) {
	l := From(ctx).Clean()
	if len(l.Tags) > 0 {
		r.Header.Set("x-litellm-tags", strings.Join(l.Tags, ","))
	}
	if l.Session != "" {
		r.Header.Set("x-litellm-session-id", l.Session)
	}
}
