package store

import (
	"net/url"
	"sort"
	"strings"
	"time"
)

// Picks: what to read next, chosen from the queue. One rule for every
// place that shows a short list (the host's dashboard, a brief), so
// they agree and none of them needs its own.

// FreshWindow is the queue page's "New today".
const FreshWindow = 24 * time.Hour

// IsWebURL reports whether u is an absolute http(s) URL with a host:
// the only kind of address a tracked link forwards to.
func IsWebURL(u string) bool {
	p, err := url.Parse(u)
	return err == nil && (p.Scheme == "http" || p.Scheme == "https") && p.Host != ""
}

// Picks returns up to n queue items to read next:
//
//   - only items never opened, with a web address (opening one takes
//     it off the list and lets the next one up);
//   - today's (added in the last 24 hours) before older ones;
//   - within each, the higher score first, then validity, then the
//     newer;
//   - one per interest before a second from any, so three picks are
//     not one topic while another topic has something.
//
// queue is not changed.
func Picks(queue []Item, now time.Time, n int) []Item {
	if n <= 0 {
		return nil
	}
	cutoff := now.Add(-FreshWindow)
	var fresh, older []Item
	for _, it := range queue {
		switch {
		case it.Opens > 0 || !IsWebURL(it.URL):
		case it.AddedAt.After(cutoff):
			fresh = append(fresh, it)
		default:
			older = append(older, it)
		}
	}
	var out []Item
	taken := map[string]bool{} // interests already on the list
	for _, tier := range [][]Item{fresh, older} {
		sort.SliceStable(tier, func(i, j int) bool { return better(tier[i], tier[j]) })
		var rest []Item
		for _, it := range tier {
			k := strings.ToLower(strings.TrimSpace(it.Interest))
			if len(out) < n && !taken[k] {
				taken[k] = true
				out = append(out, it)
			} else {
				rest = append(rest, it)
			}
		}
		for _, it := range rest {
			if len(out) >= n {
				break
			}
			out = append(out, it)
		}
	}
	return out
}

// better orders two candidates of the same age group.
func better(a, b Item) bool {
	switch {
	case a.Score != b.Score:
		return a.Score > b.Score
	case a.Validity != b.Validity:
		return a.Validity > b.Validity
	case !a.AddedAt.Equal(b.AddedAt):
		return a.AddedAt.After(b.AddedAt)
	}
	return a.Name < b.Name
}
