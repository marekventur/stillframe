// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/borje/unframeo/mobile"
)

const (
	// Held in memory while it arrives, and takes several times its size there.
	maxArchiveFile = 64 << 20
	minFreeDisk    = 4 << 30 // Leave this to the rest of the server.
	giveUpAfter    = 5       // Failures in a row, when the frame is probably off.
	archiveEvery   = 6 * time.Hour
	archiveRetry   = time.Hour
	// A file can hold up the page for a minute or more, so the family goes first.
	quietFor = 10 * time.Minute
)

// archive copies everything that is on the frame to a folder, one file at a time,
// and never removes anything there. It runs in this program because the relay
// allows one session per pairing. For each file there is ID.json, written last,
// and list.json is the frame's own list as of the last round.
type archive struct {
	dir   string
	pause time.Duration // Between two files.
	quiet func()        // Waits until nobody is using the page.
	free  func(dir string) uint64
	list  func() ([]mobile.ArchiveItem, error)
	fetch func(id int64, kind string) (*mobile.Original, error)
	by    func(id int64) string
	saved func(archived)
}

// captions of photos that were not sent from here. The frame's list has none, so
// they are known once a photo is in the archive.
type captions struct {
	mu  sync.Mutex
	all map[int64]string
}

func (c *captions) get(id int64) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.all[id]
}

func (c *captions) add(entry archived) {
	text := strings.TrimSpace(entry.Caption)
	if text == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.all == nil {
		c.all = map[int64]string{}
	}
	c.all[entry.ID] = text
}

// load reads the captions of everything in the archive.
func (c *captions) load(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") || e.Name() == "list.json" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return err
		}
		var entry archived
		if err := json.Unmarshal(data, &entry); err != nil {
			log.Printf("archive: %s: %v", e.Name(), err)
			continue
		}
		c.add(entry)
	}
	return nil
}

type archived struct {
	mobile.ArchiveItem
	Caption string `json:"caption"`
	// Who sent it, if it was sent from this page. The frame does not say.
	By        string `json:"by,omitempty"`
	File      string `json:"file"`
	Thumbnail string `json:"thumbnail,omitempty"`
	Size      int    `json:"size"`
	SHA256    string `json:"sha256"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	Header    []byte `json:"header"`
}

func (s *server) newArchive(dir string) (*archive, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := s.captions.load(dir); err != nil {
		return nil, err
	}
	onFrame := func(do func(*mobile.Connection) error) error {
		v := s.viewer
		v.acquire(context.Background())
		defer v.release()
		if err := v.connect(); err != nil {
			return err
		}
		err := do(v.conn)
		if err != nil {
			v.close() // It may have ended, or still be sending.
		}
		return err
	}
	return &archive{
		dir: dir, pause: time.Second, free: freeDisk, saved: s.captions.add,
		quiet: func() {
			for left := s.busyFor(); left > 0; left = s.busyFor() {
				time.Sleep(left)
			}
		},
		list: func() (items []mobile.ArchiveItem, err error) {
			err = onFrame(func(c *mobile.Connection) error { items, err = c.ListAll(); return err })
			return items, err
		},
		fetch: func(id int64, kind string) (o *mobile.Original, err error) {
			timeout := 40 * time.Second
			if kind != "picture" {
				timeout = 3 * time.Minute
			}
			err = onFrame(func(c *mobile.Connection) error { o, err = c.FetchOriginal(id, maxArchiveFile, timeout); return err })
			return o, err
		},
		by: func(id int64) string {
			if p := s.people[s.sent.get(id).By]; p != nil {
				return p.Name
			}
			return ""
		},
	}, nil
}

func (a *archive) run(paired func() bool) {
	wait := time.Minute
	for {
		time.Sleep(wait)
		wait = archiveEvery
		if !paired() {
			continue
		}
		if err := a.round(); err != nil {
			log.Printf("archive: %v", err)
			wait = archiveRetry
		}
	}
}

// round copies what is missing.
func (a *archive) round() error {
	a.quiet()
	items, err := a.list()
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(items, "", " ")
	if err != nil {
		return err
	}
	if err := writeFile(filepath.Join(a.dir, "list.json"), data); err != nil {
		return err
	}
	var missing []mobile.ArchiveItem
	for _, item := range items {
		if _, err := os.Stat(a.path(item.ID, "json")); errors.Is(err, os.ErrNotExist) {
			missing = append(missing, item)
		}
	}
	// Pictures first: one long video may hold up everything else for minutes.
	slices.SortStableFunc(missing, func(x, y mobile.ArchiveItem) int {
		return btoi(x.Type != "picture") - btoi(y.Type != "picture")
	})
	done, failed, tooLarge, inARow := 0, 0, 0, 0
	for _, item := range missing {
		if a.free(a.dir) < minFreeDisk {
			return fmt.Errorf("stopped after %d of %d: the disk is too full", done, len(missing))
		}
		a.quiet()
		if err := a.copy(item); errors.Is(err, mobile.ErrTooLarge) {
			log.Printf("archive: left out: %v", err)
			tooLarge++
		} else if err != nil {
			log.Printf("archive: %s %d: %v", item.Type, item.ID, err)
			failed++
			if inARow++; inARow == giveUpAfter {
				break
			}
		} else {
			done++
			inARow = 0
		}
		time.Sleep(a.pause)
	}
	log.Printf("archive: %d on the frame, %d new copied, %d failed, %d too large", len(items), done, failed, tooLarge)
	if inARow == giveUpAfter {
		return errors.New("gave up for now, too many failures in a row")
	}
	return nil
}

// busyFor is how long to wait before the page counts as unused.
func (s *server) busyFor() time.Duration {
	return time.Until(time.Unix(0, s.lastUse.Load()).Add(quietFor))
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

var plainExtension = regexp.MustCompile(`^[a-z0-9]{1,5}$`)

func (a *archive) path(id int64, ext string) string {
	return filepath.Join(a.dir, strconv.FormatInt(id, 10)+"."+ext)
}

func (a *archive) copy(item mobile.ArchiveItem) error {
	got, err := a.fetch(item.ID, item.Type)
	if err != nil {
		return err
	}
	ext := got.Extension // The frame's word, so it must not become a path or replace a file of ours.
	if !plainExtension.MatchString(ext) || ext == "json" || ext == "thumb" {
		ext = "bin"
	}
	sum := sha256.Sum256(got.Data)
	entry := archived{
		ArchiveItem: item, Caption: got.Caption, By: a.by(item.ID), File: filepath.Base(a.path(item.ID, ext)),
		Size: len(got.Data), SHA256: hex.EncodeToString(sum[:]), Width: got.Width, Height: got.Height, Header: got.Header,
	}
	if entry.Taken <= 0 {
		entry.Taken = got.Taken
	}
	if err := writeFile(a.path(item.ID, ext), got.Data); err != nil {
		return err
	}
	if len(got.Thumbnail) > 0 {
		entry.Thumbnail = filepath.Base(a.path(item.ID, "thumb"))
		if err := writeFile(a.path(item.ID, "thumb"), got.Thumbnail); err != nil {
			return err
		}
	}
	data, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	if err := writeFile(a.path(item.ID, "json"), data); err != nil {
		return err
	}
	a.saved(entry)
	return nil
}

func freeDisk(dir string) uint64 {
	var st syscall.Statfs_t
	if syscall.Statfs(dir, &st) != nil {
		return 0
	}
	return st.Bavail * uint64(st.Bsize)
}
