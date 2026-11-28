package web

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"

	"github.com/scheff-of-staff/scheff-reader/internal/store"
)

const maxSaveBytes = 64 << 10

// handleAPISaved saves one link to the library for the orchestrator
// (capture's link branch, the morning brief's links), with the API
// token:
//
//	201 {"result":"saved","path":…}          a new file
//	200 {"result":"already saved","path":…}  the URL was in saved/ already
//	400 / 413                                bad request
//
// Logs carry the source and file name only.
func (s *server) handleAPISaved(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxSaveBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var req store.SaveRequest
	if err := dec.Decode(&req); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "request too large"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	if _, err := dec.Token(); err != io.EOF {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "one JSON object expected"})
		return
	}
	name, created, err := s.cfg.Store.SaveLink(req)
	switch {
	case errors.Is(err, store.ErrInvalidSave):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": strings.TrimPrefix(err.Error(), store.ErrInvalidSave.Error()+": ")})
		return
	case err != nil:
		log.Printf("saved %s: %v", req.Source, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "couldn't save"})
		return
	}
	path := s.cfg.Store.RelPath(store.Saved, name)
	if !created {
		log.Printf("saved %s: already saved (%s)", req.Source, name)
		writeJSON(w, http.StatusOK, map[string]string{"result": "already saved", "path": path})
		return
	}
	log.Printf("saved %s: %s", req.Source, name)
	writeJSON(w, http.StatusCreated, map[string]string{"result": "saved", "path": path})
}
