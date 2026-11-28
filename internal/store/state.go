package store

import (
	"encoding/json"
	"strings"
)

// GatherState is 07_Reading/gather_state.json: when the gather last ran
// and what it did. Field order matches the file the workflow wrote.
type GatherState struct {
	LegacyImported string       `json:"legacy_imported,omitempty"`
	LastRun        string       `json:"last_run,omitempty"`
	LastStats      *GatherStats `json:"last_stats,omitempty"`
}

// GatherStats are one run's counts.
type GatherStats struct {
	Aged              int      `json:"aged"`
	Imported          int      `json:"imported"`
	WebCandidates     int      `json:"web_candidates"`
	RSSCandidates     int      `json:"rss_candidates"`
	RSSMatched        int      `json:"rss_matched"`
	Added             int      `json:"added"`
	Errors            []string `json:"errors"`
	InterestsSearched int      `json:"interests_searched"`
}

// GatherState reads the state file; a missing file is the zero value.
func (s *Store) GatherState() (GatherState, error) {
	var st GatherState
	raw, err := readFile(s.readingPath("gather_state.json"))
	if err == ErrNotFound {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	err = json.Unmarshal([]byte(raw), &st)
	return st, err
}

// SaveGatherState writes the state file (two-space JSON, trailing newline).
func (s *Store) SaveGatherState(st GatherState) error {
	if st.LastStats != nil && st.LastStats.Errors == nil {
		st.LastStats.Errors = []string{}
	}
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(st); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return atomicWrite(s.readingPath("gather_state.json"), []byte(b.String()))
}
