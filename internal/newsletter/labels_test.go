package newsletter

import (
	"context"
	"slices"
	"testing"

	"github.com/scheff-of-staff/scheff-reader/internal/usage"
)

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

func TestEachNewsletterCallIsLabelled(t *testing.T) {
	p, _, msgs, fm := setup(t)
	lm := &labelModel{fakeModel: fm}
	p.Model = lm
	if _, err := p.Process(context.Background(), msgs...); err != nil {
		t.Fatal(err)
	}
	if len(lm.labels) < 2 {
		t.Fatalf("model calls %d; the scenario has several newsletters", len(lm.labels))
	}
	for i, l := range lm.labels {
		// One call per message, so no session: the stage says it all.
		if want := []string{"service:reader", "kind:reading", "stage:newsletter"}; !slices.Equal(l.Tags, want) || l.Session != "" {
			t.Errorf("call %d labels %+v", i, l)
		}
	}
}
