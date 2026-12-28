package gather

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/scheff-of-staff/scheff-reader/internal/forager"
	"github.com/scheff-of-staff/scheff-reader/internal/usage"
)

// labelForager notes the labels each gather carried, then answers as
// fakeForager does.
type labelForager struct {
	*fakeForager
	labels []usage.Labels
}

func (f *labelForager) Gather(ctx context.Context, req forager.Request) (*forager.Result, error) {
	f.labels = append(f.labels, usage.From(ctx))
	return f.fakeForager.Gather(ctx, req)
}

// labelModel notes the labels each model call carried, then answers as
// fakeModel does.
type labelModel struct {
	*fakeModel
	labels []usage.Labels
}

func (m *labelModel) JSON(ctx context.Context, system, user string, maxTokens int, out any) error {
	m.labels = append(m.labels, usage.From(ctx))
	return m.fakeModel.JSON(ctx, system, user, maxTokens, out)
}

func labelled(t *testing.T) (*Gatherer, *labelForager, *labelModel) {
	t.Helper()
	g, _, ff, fm, _ := setup(t)
	lf := &labelForager{fakeForager: ff}
	lm := &labelModel{fakeModel: fm}
	g.Forager, g.Model = lf, lm
	return g, lf, lm
}

func TestARunLabelsEveryCall(t *testing.T) {
	g, lf, lm := labelled(t)
	if _, err := g.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	const session = "reading/gather/20261122T100000Z" // fixedNow
	var web, seeds int
	for i, l := range lf.labels {
		req := lf.calls[i]
		if len(req.Seeds) > 0 {
			seeds++
		} else {
			web++
		}
		// No stage: forager names its own (gather-score).
		if want := []string{"service:reader", "kind:reading"}; !slices.Equal(l.Tags, want) || l.Session != session {
			t.Errorf("forager call %d (%v): labels %+v", i, req.Providers, l)
		}
	}
	if web == 0 || seeds == 0 {
		t.Fatalf("the scenario should search the web and fetch RSS picks: web %d, seeds %d", web, seeds)
	}
	if len(lm.labels) != 1 {
		t.Fatalf("model calls %d, want 1", len(lm.labels))
	}
	if l := lm.labels[0]; !slices.Equal(l.Tags, []string{"service:reader", "kind:reading", "stage:classify"}) || l.Session != session {
		t.Errorf("classify labels %+v", l)
	}
}

func TestEachRunHasItsOwnSession(t *testing.T) {
	g, lf, lm := labelled(t)
	g.Now = func() time.Time { return fixedNow.Add(61*time.Minute + time.Second) }
	if _, err := g.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(lf.labels) == 0 || len(lm.labels) == 0 {
		t.Fatalf("calls: forager %d, model %d", len(lf.labels), len(lm.labels))
	}
	for _, l := range append(lf.labels, lm.labels...) {
		if l.Session != "reading/gather/20261122T110101Z" {
			t.Errorf("session %q", l.Session)
		}
	}
}
