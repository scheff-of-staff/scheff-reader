package newsletter

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// P5c: a model outage leaves the newsletter unrecorded, so scheff-intake
// delivers it again on a later poll; a model that answered badly is
// still recorded (TestParityNewsletter's "Broken" message).

type outageErr struct{}

func (outageErr) Error() string     { return "llm unreachable: connection refused" }
func (outageErr) Unavailable() bool { return true }

// downAfter answers like inner for the first n calls, then is down.
type downAfter struct {
	inner Model
	n     int
	calls int
}

func (d *downAfter) JSON(ctx context.Context, system, user string, maxTokens int, out any) error {
	d.calls++
	if d.calls > d.n {
		return outageErr{}
	}
	return d.inner.JSON(ctx, system, user, maxTokens, out)
}

func queueCount(t *testing.T, root string) int {
	t.Helper()
	es, _ := os.ReadDir(filepath.Join(root, "07_Reading", "queue"))
	return len(es)
}

func TestModelOutageIsNotRecorded(t *testing.T) {
	p, root, msgs, fm := setup(t)
	before := queueCount(t, root)
	p.Model = &downAfter{inner: fm, n: 0}
	res, err := p.Process(context.Background(), msgs[0])
	if !errors.Is(err, ErrModelUnavailable) {
		t.Fatalf("err = %v, want ErrModelUnavailable", err)
	}
	if len(res) != 0 {
		t.Fatalf("results %+v", res)
	}
	if seen, _ := p.Seen(msgs[0].ID); seen {
		t.Fatal("an outage was recorded; the newsletter would never be retried")
	}
	if queueCount(t, root) != before {
		t.Fatal("queue changed during an outage")
	}
	// Back up: the retry is processed and recorded.
	p.Model = fm
	res, err = p.Process(context.Background(), msgs[0])
	if err != nil || len(res) != 1 || res[0].Result != "included" {
		t.Fatalf("retry: %+v %v", res, err)
	}
	if seen, _ := p.Seen(msgs[0].ID); !seen {
		t.Fatal("retry not recorded")
	}
}

func TestOutageMidBatchKeepsEarlierRecords(t *testing.T) {
	p, _, msgs, fm := setup(t)
	second := msgs[0]
	second.ID = msgs[0].ID + "-second"
	p.Model = &downAfter{inner: fm, n: 1}
	res, err := p.Process(context.Background(), msgs[0], second)
	if !errors.Is(err, ErrModelUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if len(res) != 1 || res[0].ID != msgs[0].ID {
		t.Fatalf("results %+v", res)
	}
	if seen, _ := p.Seen(msgs[0].ID); !seen {
		t.Fatal("the message processed before the outage must stay recorded")
	}
	if seen, _ := p.Seen(second.ID); seen {
		t.Fatal("the message hit by the outage must not be recorded")
	}
}

func TestPlainModelErrorStillRecorded(t *testing.T) {
	p, _, msgs, _ := setup(t)
	p.Model = &errModel{err: errors.New("model did not return JSON: x")}
	res, err := p.Process(context.Background(), msgs[0])
	if err != nil || len(res) != 1 || res[0].Result != "error: model did not return JSON: x" {
		t.Fatalf("%+v %v", res, err)
	}
	if seen, _ := p.Seen(msgs[0].ID); !seen {
		t.Fatal("a bad answer is recorded, not retried")
	}
}

type errModel struct{ err error }

func (m *errModel) JSON(context.Context, string, string, int, any) error { return m.err }
