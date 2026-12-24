// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/borje/unframeo/mobile"
)

func TestArchive(t *testing.T) {
	dir := t.TempDir()
	items := []mobile.ArchiveItem{{ID: 5, Type: "video"}, {ID: -7, Type: "picture", Received: 9}, {ID: 8, Type: "picture"}}
	var asked []int64
	broken := int64(8)
	space := uint64(minFreeDisk)
	quiets := 0
	a := &archive{
		quiet: func() { quiets++ },
		saved: func(archived) {},
		dir:   dir, free: func(string) uint64 { return space },
		list: func() ([]mobile.ArchiveItem, error) { return items, nil },
		by:   func(id int64) string { return map[int64]string{-7: "Anna"}[id] },
		fetch: func(id int64, _ string) (*mobile.Original, error) {
			asked = append(asked, id)
			if id >= 200 {
				return nil, fmt.Errorf("too large%w", mobile.ErrTooLarge)
			}
			if id == broken {
				return nil, errors.New("broken")
			}
			return &mobile.Original{Data: []byte("photo"), Extension: "../../x", Caption: "Grüße", Header: []byte{1}}, nil
		},
	}
	round := func(want ...int64) {
		t.Helper()
		asked = nil
		if err := a.round(); err != nil {
			t.Fatal(err)
		}
		if len(asked) != len(want) {
			t.Fatalf("asked for %v, want %v", asked, want)
		}
		for i := range want {
			if asked[i] != want[i] {
				t.Fatalf("asked for %v, want %v", asked, want)
			}
		}
	}
	round(-7, 8, 5) // Pictures first.
	var got archived
	data, _ := os.ReadFile(filepath.Join(dir, "-7.json"))
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.ID != -7 || got.By != "Anna" || got.Caption != "Grüße" || got.File != "-7.bin" || got.Size != 5 || got.Received != 9 {
		t.Errorf("%+v", got)
	}
	if file, _ := os.ReadFile(filepath.Join(dir, got.File)); string(file) != "photo" {
		t.Errorf("file: %q", file)
	}
	var c captions
	if err := c.load(dir); err != nil || c.get(-7) != "Grüße" || c.get(8) != "" {
		t.Errorf("captions: %v %v", c.all, err)
	}
	round(8) // Only what failed.

	broken, items = 0, items[2:] // Two are gone from the frame, and stay here.
	round(8)
	if _, err := os.Stat(filepath.Join(dir, "5.json")); err != nil {
		t.Error(err)
	}

	items = nil
	for id := range int64(20) {
		items = append(items, mobile.ArchiveItem{ID: 100 + id, Type: "picture"})
	}
	good := a.fetch
	a.fetch = func(id int64, _ string) (*mobile.Original, error) {
		asked = append(asked, id)
		return nil, errors.New("off")
	}
	asked = nil
	if err := a.round(); err == nil || len(asked) != giveUpAfter {
		t.Errorf("with the frame off: %v after %d", err, len(asked))
	}
	a.fetch, items = good, nil
	for id := range int64(giveUpAfter + 2) {
		items = append(items, mobile.ArchiveItem{ID: 200 + id, Type: "video"})
	}
	quiets = 0
	round(200, 201, 202, 203, 204, 205, 206) // Too large is no reason to give up.
	if quiets != 8 {
		t.Errorf("waited for a quiet moment %d times", quiets)
	}
	a.fetch, asked, space = good, nil, minFreeDisk-1
	if err := a.round(); err == nil || len(asked) != 0 {
		t.Errorf("with a full disk: %v after %d", err, len(asked))
	}
}

func TestQuiet(t *testing.T) {
	s := testServer(t, false)
	s.do(call{method: "GET", path: "/", loggedOut: true})
	s.do(call{method: "GET", path: "/login", loggedOut: true})
	if s.busyFor() > 0 {
		t.Error("strangers can hold up the archive")
	}
	s.do(call{method: "GET", path: "/api/status"})
	if left := s.busyFor(); left < quietFor-time.Minute || left > quietFor {
		t.Errorf("busy for %v after somebody used the page", left)
	}
}
