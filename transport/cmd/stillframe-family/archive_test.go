// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/borje/unframeo/internal/config"
	"github.com/borje/unframeo/internal/sdg"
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

func TestGalleryFromTheArchiveWhileTheFrameIsOff(t *testing.T) {
	s := testServer(t, false)
	// Paired, but with a frame id that is none: fails before it uses the network.
	cfg, _, err := config.Create(s.viewer.path)
	if err != nil {
		t.Fatal(err)
	}
	id := sdg.PeerID{1}
	if _, err := cfg.AddFrame("frame", id); err != nil {
		t.Fatal(err)
	}
	pairing, _ := os.ReadFile(s.viewer.path)
	os.WriteFile(s.viewer.path, bytes.Replace(pairing, []byte(id.String()), []byte("none"), 1), 0o600)
	if !s.viewer.paired() {
		t.Fatal("the test pairing is not valid")
	}
	if got := s.do(call{method: "GET", path: "/api/photos"}); got.Code != 502 {
		t.Fatalf("without an archive: %d", got.Code)
	}

	photo := image.NewGray(image.Rect(0, 0, 1200, 600))
	var file bytes.Buffer
	jpeg.Encode(&file, photo, nil)
	a, err := s.newArchive(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.archive = a
	items := []mobile.ArchiveItem{
		{ID: 1, Type: "picture", Visible: true, Received: 10}, {ID: 2, Type: "picture", Visible: false},
		{ID: 3, Type: "video", Visible: true}, {ID: 4, Type: "picture", Visible: true},
	}
	a.pause, a.quiet, a.free = 0, func() {}, func(string) uint64 { return minFreeDisk }
	a.list = func() ([]mobile.ArchiveItem, error) { return items, nil }
	a.fetch = func(id int64, _ string) (*mobile.Original, error) {
		if id == 4 {
			return nil, errors.New("not copied yet")
		}
		return &mobile.Original{Data: file.Bytes(), Extension: "jpg", Caption: "Hallo"}, nil
	}
	if err := a.round(); err != nil {
		t.Fatal(err)
	}
	ids := func() (out []string) {
		t.Helper()
		var g struct {
			Offline, CanDelete bool
			Photos             []struct{ ID, Caption string }
		}
		got := s.do(call{method: "GET", path: "/api/photos"})
		if err := json.Unmarshal(got.Body.Bytes(), &g); err != nil || got.Code != 200 || !g.Offline || g.CanDelete {
			t.Fatalf("%d %s", got.Code, got.Body)
		}
		for _, p := range g.Photos {
			out = append(out, p.ID+p.Caption)
		}
		return out
	}
	if got := ids(); len(got) != 1 || got[0] != "1Hallo" {
		t.Errorf("shown: %v", got)
	}
	small := s.do(call{method: "GET", path: "/api/photos/1?klein"})
	if c, err := jpeg.DecodeConfig(small.Body); err != nil || c.Width != 570 || c.Height != 285 {
		t.Errorf("preview: %+v %v", c, err)
	}
	if big := s.do(call{method: "GET", path: "/api/photos/1"}); !bytes.Equal(big.Body.Bytes(), file.Bytes()) {
		t.Error("the large photo is not the original")
	}
	if got := s.do(call{method: "GET", path: "/api/photos/1", loggedOut: true}).Code; got == 200 {
		t.Error("strangers can see the archive")
	}

	// Deleted here: gone from the page, also after a round with an older list
	// and after a restart, but not from the archive.
	s.previews.drop(1)
	if err := a.deleted(1); err != nil {
		t.Fatal(err)
	}
	if err := a.round(); err != nil {
		t.Fatal(err)
	}
	if again, err := s.newArchive(a.dir); err != nil || len(again.listing()) != 1 || again.listing()[0].ID != 2 {
		t.Error("after a restart:", err)
	}
	if got := s.do(call{method: "GET", path: "/api/photos/1"}).Code; got != 502 {
		t.Errorf("a deleted photo: %d", got)
	}
	if _, err := os.Stat(filepath.Join(a.dir, "1.jpg")); err != nil {
		t.Error(err)
	}
}

func TestShrinkRefusesHugeImages(t *testing.T) {
	var file bytes.Buffer
	png.Encode(&file, image.NewPaletted(image.Rect(0, 0, 5000, 4100), color.Palette{color.Black}))
	if _, err := shrink(file.Bytes()); err == nil {
		t.Error("decoded 20.5 million pixels")
	}
}
