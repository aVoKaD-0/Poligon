package integration

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// EnableLedger must be called before serving. Only hashed bindings survive a
// restart. A lost attempt must never be recreated under its original scope.
func (s *Server) EnableLedger(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Type().IsRegular() && filepath.Ext(entry.Name()) == ".binding" {
			info, err := entry.Info()
			if err != nil {
				return err
			}
			if time.Since(info.ModTime()) > 30*24*time.Hour {
				if err = os.Remove(filepath.Join(dir, entry.Name())); err != nil {
					return err
				}
			}
		}
	}
	s.ledger = dir
	return nil
}
func (s *Server) binding(scope Scope) string {
	data, _ := json.Marshal(scope)
	return filepath.Join(s.ledger, digest(data)+".binding")
}
func (s *Server) lost(scope Scope, id string) bool {
	if s.ledger == "" {
		return false
	}
	b, err := os.ReadFile(s.binding(scope))
	return err == nil && string(b) == digest([]byte(id))
}
func (s *Server) claim(scope Scope, id string) error {
	if s.ledger == "" {
		return nil
	}
	f, err := os.OpenFile(s.binding(scope), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err = f.WriteString(digest([]byte(id))); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	dir, err := os.Open(s.ledger)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
func (s *Server) claimStatus(scope Scope, id string) int {
	err := s.claim(scope, id)
	if errors.Is(err, os.ErrExist) {
		if s.lost(scope, id) {
			return 410
		}
		return 409
	}
	if err != nil {
		return 503
	}
	return 0
}
