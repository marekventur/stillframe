// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// writeFile replaces a file in one step, readable by this user only.
func writeFile(path string, data []byte) error {
	temp, err := os.CreateTemp(filepath.Dir(path), ".new-*") // Mode 0600.
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	_, err = temp.Write(data)
	if err == nil {
		err = temp.Sync()
	}
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}

type member struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// family is the hand-written list of people. Viewer is the one whose pairing
// reads the frame's photos, and deletes them, for everybody.
type family struct {
	Viewer string   `json:"viewer"`
	People []member `json:"people"`
}

// An id is also a file name.
var memberID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

func loadFamily(path string) (*family, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f family
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	seen := map[string]bool{}
	for _, m := range f.People {
		if !memberID.MatchString(m.ID) || strings.TrimSpace(m.Name) == "" || len(m.Name) > 80 {
			return nil, fmt.Errorf("%s: %q needs a name and an id of a-z, 0-9 and -", path, m.ID)
		}
		if seen[m.ID] {
			return nil, fmt.Errorf("%s: the id %q is used twice", path, m.ID)
		}
		seen[m.ID] = true
	}
	if !seen[f.Viewer] {
		return nil, errors.New(path + ": viewer must be the id of one of the people")
	}
	return &f, nil
}

// senders remembers who sent which photo: the frame's own list does not say.
type senders struct {
	path string
	mu   sync.Mutex
	by   map[int64]string
}

func loadSenders(path string) (*senders, error) {
	s := &senders{path: path, by: map[int64]string{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	return s, json.Unmarshal(data, &s.by)
}

func (s *senders) of(photo int64) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.by[photo]
}

func (s *senders) set(photo int64, person string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if person == "" {
		delete(s.by, photo)
	} else {
		s.by[photo] = person
	}
	data, err := json.Marshal(s.by)
	if err != nil {
		return err
	}
	return writeFile(s.path, data)
}
