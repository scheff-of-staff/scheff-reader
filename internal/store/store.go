// Package store reads and writes the reading list in a folder of
// Markdown files: the layout a Scheff of Staff vault keeps under
// 07_Reading/ (see scheffofstaff docs/contracts.md §1, §3 and
// docs/reading.md).
//
//	<root>/07_Reading/queue/<file>.md     to read
//	<root>/07_Reading/saved/<file>.md     library
//	<root>/07_Reading/archive/<file>.md   done / discarded / expired
//	<root>/07_Reading/discarded_urls.txt  never re-add these URLs
//	<root>/07_Reading/gather_state.json   last gather run
//	<root>/06_Reference/interests.md      topics (written only on an operator action)
//	<root>/06_Reference/reading_sources.md  RSS feeds (read-only)
//
// One file per item; the folder is the state. Every format here is
// byte-compatible with the n8n workflows this package replaces
// (reading_gather, reading_triage, reading_untriage,
// reading_interests_update); testdata/parity holds the goldens.
//
// Write scope is enforced here, not by callers: item paths are built
// from a known folder and a validated file name, then re-checked after
// cleaning to sit inside that folder.
package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Folders an item can live in.
const (
	Queue   = "queue"
	Saved   = "saved"
	Archive = "archive"
)

// ErrNotFound is returned when an item or file doesn't exist.
var ErrNotFound = errors.New("not found")

// ErrNotAllowed is returned for an action the item's folder doesn't
// permit (e.g. Done on a saved item, Restore outside the archive).
var ErrNotAllowed = errors.New("not allowed")

// itemNameRe is the file-name shape the workflows accept.
var itemNameRe = regexp.MustCompile(`^[A-Za-z0-9._-]+\.md$`)

// Store is a handle on a reading folder.
type Store struct {
	Root         string // vault or standalone folder
	ReadingDir   string // relative; "07_Reading" by default
	ReferenceDir string // relative; "06_Reference" by default
	Now          func() time.Time

	mu sync.Mutex // serialises every write
}

// New returns a Store with the Scheff vault defaults.
func New(root string) *Store {
	return &Store{Root: root, ReadingDir: "07_Reading", ReferenceDir: "06_Reference"}
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// iso is JavaScript's Date.toISOString(): UTC, milliseconds, "Z".
func iso(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

func (s *Store) readingPath(parts ...string) string {
	return filepath.Join(append([]string{s.Root, s.ReadingDir}, parts...)...)
}

func (s *Store) referencePath(name string) string {
	return filepath.Join(s.Root, s.ReferenceDir, name)
}

func validFolder(folder string) bool {
	return folder == Queue || folder == Saved || folder == Archive
}

// itemPath returns <root>/<reading>/<folder>/<name>, refusing unknown
// folders, malformed names and anything that cleans outside the folder.
func (s *Store) itemPath(folder, name string) (string, error) {
	if !validFolder(folder) {
		return "", fmt.Errorf("unknown folder %q", folder)
	}
	if !itemNameRe.MatchString(name) {
		return "", fmt.Errorf("invalid item name %q", name)
	}
	dir := s.readingPath(folder)
	p := filepath.Clean(filepath.Join(dir, name))
	if filepath.Dir(p) != dir {
		return "", fmt.Errorf("path escapes %s: %s", folder, name)
	}
	return p, nil
}

// RelPath is the vault-relative path of an item, e.g.
// "07_Reading/queue/2026-11-22-x.md".
func (s *Store) RelPath(folder, name string) string {
	return filepath.ToSlash(filepath.Join(s.ReadingDir, folder, name))
}

func readFile(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", ErrNotFound
		}
		return "", err
	}
	return string(b), nil
}

// atomicWrite writes via a temporary file and rename, so readers never
// see a half-written item.
func atomicWrite(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp-reader"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// trimJS is JavaScript's String.prototype.trim (Unicode whitespace).
func trimJS(s string) string { return strings.TrimSpace(s) }
