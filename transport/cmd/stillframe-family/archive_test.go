// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/borje/unframeo/mobile"
)

func TestArchive(t *testing.T) {
	dir := t.TempDir()
	items := []mobile.ArchiveItem{{ID: 5, Type: "video"}, {ID: -7, Type: "picture", Received: 9}, {ID: 8, Type: "picture"}}
	var asked []int64
	broken := int64(8)
	space := uint64(minFreeDisk)
	a := &archive{
		dir: dir, free: func(string) uint64 { return space },
		list: func() ([]mobile.ArchiveItem, error) { return items, nil },
		by:   func(id int64) string { return map[int64]string{-7: "Anna"}[id] },
		fetch: func(id int64, _ string) (*mobile.Original, error) {
			asked = append(asked, id)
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
	a.fetch, asked, space = good, nil, minFreeDisk-1
	if err := a.round(); err == nil || len(asked) != 0 {
		t.Errorf("with a full disk: %v after %d", err, len(asked))
	}
}
