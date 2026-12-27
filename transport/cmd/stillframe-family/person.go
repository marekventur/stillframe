// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"encoding/json"
	"time"

	"github.com/borje/unframeo/mobile"
)

const (
	idleTime = 30 * time.Second
	// Downloads are held in memory, and a frame can also hold long videos.
	maxDownload = 32 << 20
	// The local label for the frame in a new pairing. A file that was made by
	// another Stillframe may use a different one.
	newLabel = "frame"
)

// person is one family member with their own pairing, so that the frame knows
// them as a friend of their own. The relay allows one session per pairing, so
// everything on it runs under gate.
type person struct {
	member
	path string

	gate   chan struct{}
	conn   *mobile.Connection
	listed bool
	idle   *time.Timer
}

// label is the frame's name in this person's pairing file, or empty without one.
func (p *person) label() string {
	var names []string
	data, err := mobile.Frames(p.path)
	if err != nil || json.Unmarshal([]byte(data), &names) != nil || len(names) == 0 {
		return ""
	}
	return names[0]
}

func (p *person) paired() bool { return p.label() != "" }

func (p *person) pair(code string) error {
	return mobile.Pair(p.path, code, newLabel, p.Name)
}

func (p *person) acquire(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case p.gate <- struct{}{}:
	}
	if p.idle != nil {
		p.idle.Stop()
		p.idle = nil
	}
	return true
}

func (p *person) release() {
	if p.conn != nil {
		var timer *time.Timer
		timer = time.AfterFunc(idleTime, func() {
			p.gate <- struct{}{}
			defer func() { <-p.gate }()
			// A new request may have replaced the timer while this waited.
			if p.idle == timer {
				p.close()
			}
		})
		p.idle = timer
	}
	<-p.gate
}

func (p *person) close() {
	if p.conn != nil {
		p.conn.Close()
	}
	p.conn, p.listed, p.idle = nil, false, nil
}

func (p *person) connect() error {
	if p.conn != nil {
		return nil
	}
	conn, err := mobile.Connect(p.path, p.label())
	if err == nil {
		conn.MaxPhotoBytes = maxDownload
		p.conn = conn
	}
	return err
}

type listing struct {
	CanView, CanManage        bool
	ScreenWidth, ScreenHeight int
	Photos                    []listedPhoto
}

type listedPhoto struct {
	ID, PhotoDate, UploadDate int64
	Visible                   bool
}

// list asks the frame for its photos. A connection that went stale while idle
// gets one more try.
func (p *person) list() (*listing, error) {
	reused := p.conn != nil
	if err := p.connect(); err != nil {
		return nil, err
	}
	data, err := p.conn.ListPhotos()
	if err != nil {
		p.close()
		if reused {
			return p.list()
		}
		return nil, err
	}
	p.listed = true
	var l listing
	return &l, json.Unmarshal([]byte(data), &l)
}

// listOnce is for actions on one photo, which need a list in this session.
func (p *person) listOnce() error {
	if p.conn != nil && p.listed {
		return nil
	}
	_, err := p.list()
	return err
}
