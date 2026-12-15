package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/lab-report-generator-qr-verify/internal/lab"
)

// Store keeps the register in memory and on disk in one plain JSON file, and
// holds the lab's signing key, which lives in a second file of its own.
//
// Two files, deliberately:
//
//   - the data file holds patients' names and their results. It is health data
//     about named people. It is written owner-only and it is the file the lab
//     backs up.
//   - the key file holds the 32-byte seed of the signing key. It is the lab's
//     identity: anybody who copies it can issue reports that verify as this
//     lab's. It must NOT be in the same backup that gets emailed around, and
//     keeping it in a second file is what makes that possible.
//
// Writes go to a temporary file in the same directory and are renamed over the
// old one, so an interrupted write leaves the previous good file intact.
type Store struct {
	mu       sync.RWMutex
	path     string
	keyPath  string
	register *lab.Register
	key      *lab.KeyPair
}

// keyFile is the on-disk shape of the key file.
type keyFile struct {
	Algorithm string `json:"algorithm"`
	Created   string `json:"created"`
	Note      string `json:"note"`
	PublicKey string `json:"publicKey"`
	Seed      string `json:"seed"`
}

const keyFileNote = "This file is this laboratory's signing identity. Anybody who copies it can issue reports that verify as yours. Keep it owner-readable, keep it out of shared backups, and do not put it in version control. The publicKey below is the half you publish."

// OpenStore loads the data file and the key file, generating a signing key the
// first time the tool runs. Neither file is created until there is something to
// save, except the key file, which is written as soon as it is generated — a
// key that existed only in memory would make every report issued before the
// next restart unverifiable afterwards.
func OpenStore(path, keyPath string) (*Store, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("data file %s: %w", path, err)
	}
	absoluteKey, err := filepath.Abs(keyPath)
	if err != nil {
		return nil, fmt.Errorf("key file %s: %w", keyPath, err)
	}
	s := &Store{path: absolute, keyPath: absoluteKey, register: lab.NewRegister()}

	raw, err := os.ReadFile(absolute)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// A first run: the starter catalog stands, with no reference range in it.
	case err != nil:
		return nil, fmt.Errorf("could not read the data file %s: %w", absolute, err)
	case len(raw) == 0:
	default:
		loaded := &lab.Register{}
		if err := json.Unmarshal(raw, loaded); err != nil {
			return nil, fmt.Errorf("the data file %s is not valid JSON: %w", absolute, err)
		}
		loaded.Normalise()
		s.register = loaded
	}

	if err := s.loadOrCreateKey(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) loadOrCreateKey() error {
	raw, err := os.ReadFile(s.keyPath)
	if errors.Is(err, fs.ErrNotExist) {
		key, err := lab.NewKeyPair()
		if err != nil {
			return err
		}
		s.key = key
		return s.saveKey()
	}
	if err != nil {
		return fmt.Errorf("could not read the key file %s: %w", s.keyPath, err)
	}
	var file keyFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return fmt.Errorf("the key file %s is not valid JSON: %w", s.keyPath, err)
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(file.Seed))
	if err != nil {
		return fmt.Errorf("the key file %s does not hold a readable seed: %w", s.keyPath, err)
	}
	key, err := lab.KeyPairFromSeed(seed)
	if err != nil {
		return fmt.Errorf("the key file %s: %w", s.keyPath, err)
	}
	s.key = key
	return nil
}

func (s *Store) saveKey() error {
	file := keyFile{
		Algorithm: "ed25519",
		Created:   time.Now().Format(time.RFC3339),
		Note:      keyFileNote,
		PublicKey: s.key.PublicBase64(),
		Seed:      base64.StdEncoding.EncodeToString(s.key.Seed()),
	}
	raw, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomically(s.keyPath, append(raw, '\n'))
}

// Path is the data file, printed at startup and shown in the interface so the
// lab always knows which file it is editing and which file to back up.
func (s *Store) Path() string { return s.path }

// KeyPath is the key file.
func (s *Store) KeyPath() string { return s.keyPath }

// Key is the lab's signing key.
func (s *Store) Key() *lab.KeyPair { return s.key }

// Read runs fn against the register under a read lock.
func (s *Store) Read(fn func(r *lab.Register)) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	fn(s.register)
}

// Write runs fn against the register under a write lock and saves the file if
// fn succeeds. Nothing is saved if fn fails.
func (s *Store) Write(fn func(r *lab.Register) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := fn(s.register); err != nil {
		return err
	}
	return s.save()
}

// ReplaceCatalog swaps the test catalog for an imported one, keeping the lab's
// details and every report that has already been issued. A report keeps its own
// frozen copy of everything it printed, so replacing the catalog cannot reach
// back into one.
func (s *Store) ReplaceCatalog(tests []lab.Test) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.register.Tests = tests
	// Drop panel entries that point at tests the new catalog does not have.
	index := s.register.ByCode()
	kept := s.register.Panels[:0]
	for _, panel := range s.register.Panels {
		members := panel.Tests[:0]
		for _, code := range panel.Tests {
			if _, ok := index[code]; ok {
				members = append(members, code)
			}
		}
		panel.Tests = members
		if len(panel.Tests) > 0 {
			kept = append(kept, panel)
		}
	}
	s.register.Panels = kept
	s.register.Normalise()
	return s.save()
}

func (s *Store) save() error {
	raw, err := json.MarshalIndent(s.register, "", "  ")
	if err != nil {
		return fmt.Errorf("could not encode the register: %w", err)
	}
	return writeFileAtomically(s.path, append(raw, '\n'))
}

// writeFileAtomically writes owner-only, through a temporary file in the same
// directory, flushed and then renamed over the target.
func writeFileAtomically(path string, raw []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("could not create %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("could not write beside %s: %w", path, err)
	}
	name := tmp.Name()
	defer os.Remove(name) // harmless once the rename has happened

	// Patients' results and a signing key. Readable by their owner and by
	// nobody else.
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("could not set permissions on %s: %w", name, err)
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return fmt.Errorf("could not write %s: %w", name, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("could not flush %s: %w", name, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("could not close %s: %w", name, err)
	}
	if err := os.Rename(name, path); err != nil {
		return fmt.Errorf("could not replace %s: %w", path, err)
	}
	return nil
}
