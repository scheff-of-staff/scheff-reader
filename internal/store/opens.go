package store

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Opens: the reader records when a source link was followed, in the
// item's own front matter, so the signal travels with the item through
// save, done and expiry:
//
//	opened_at:      first open
//	last_opened_at: latest open
//	opens:          how many
//
// These three keys are the reader's own (no workflow wrote them); they
// are added on the first open and absent before it.

// maxOpens stops the counter: past this the item is plainly read, and
// a link followed in a loop can't grow the file.
const maxOpens = 9999

var itemIDRe = regexp.MustCompile(`^[0-9a-f]{16}$`)

// ItemID identifies an item by its URL, the way the gather does (trimmed,
// #fragment dropped): the first 16 hex characters of its SHA-256. The
// file name can't serve: the same name may sit in two folders with
// different articles, and a file is renamed when it moves onto a taken
// name. An item without a URL has no id.
func ItemID(url string) string {
	n := NormURL(url)
	if n == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(n))
	return hex.EncodeToString(sum[:8])
}

// FindByID returns the item with that id: queue first, then saved, then
// the archive (an opened link should still work after the item expired).
func (s *Store) FindByID(id string) (Item, error) {
	if !itemIDRe.MatchString(id) {
		return Item{}, ErrNotFound
	}
	for _, folder := range []string{Queue, Saved, Archive} {
		items, err := s.List(folder)
		if err != nil {
			return Item{}, err
		}
		for _, it := range items {
			if it.ID == id {
				return it, nil
			}
		}
	}
	return Item{}, ErrNotFound
}

// RecordOpen notes that the item's source link was followed: opened_at
// on the first open, last_opened_at and the count on every one. The
// item stays where it is; nothing else in the file changes.
func (s *Store) RecordOpen(folder, name string) error {
	p, err := s.itemPath(folder, name)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	raw, err := readFile(p)
	if err != nil {
		return err
	}
	fm, rest, ok := splitItem(raw)
	if !ok {
		return fmt.Errorf("item has no front matter: %s", s.RelPath(folder, name))
	}
	now := iso(s.now())
	if fmGet(fm, "opened_at") == "" {
		fm = fmSet(fm, "opened_at", now)
	}
	fm = fmSet(fm, "last_opened_at", now)
	n, _ := strconv.Atoi(fmGet(fm, "opens"))
	if n < 0 {
		n = 0
	}
	if n < maxOpens {
		n++
	}
	fm = fmSet(fm, "opens", strconv.Itoa(n))
	return atomicWrite(p, []byte("---\n"+strings.TrimRight(fm, "\n")+"\n---"+rest))
}
