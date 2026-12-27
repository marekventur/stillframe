// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	_ "image/png"
	"sync"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	previewSide = 570 // As large as the frame's own previews.
	// Decoding can take over 20 bytes per pixel, and anyone paired can send anything.
	maxPreviewPixels = 20_000_000
)

// shrink makes a preview of a photo from the archive. Frameo's apps turn photos
// upright before sending, so there is no rotation to look for.
func shrink(data []byte) ([]byte, error) {
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	w, h := config.Width, config.Height
	if w <= 0 || h <= 0 || w > maxPreviewPixels/h {
		return nil, errors.New("too many pixels for a preview")
	}
	photo, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if long := max(w, h); long > previewSide {
		w, h = max(1, w*previewSide/long), max(1, h*previewSide/long)
	}
	small := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.BiLinear.Scale(small, small.Bounds(), photo, photo.Bounds(), draw.Src, nil)
	var out bytes.Buffer
	err = jpeg.Encode(&out, small, &jpeg.Options{Quality: 80})
	return out.Bytes(), err
}

// previews keeps small copies of the frame's photos in memory, never on disk.
// Fetching one through the relay is slow and they go one at a time.
type previews struct {
	mu        sync.Mutex
	size, max int
	order     []int64
	data      map[int64][]byte
}

func newPreviews(max int) *previews { return &previews{max: max, data: map[int64][]byte{}} }

func (p *previews) get(id int64) []byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.data[id]
}

func (p *previews) put(id int64, data []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.data[id] != nil || len(data) > p.max/8 {
		return
	}
	p.data[id] = data
	p.order = append(p.order, id)
	p.size += len(data)
	for p.size > p.max { // Oldest first.
		p.size -= len(p.data[p.order[0]])
		delete(p.data, p.order[0])
		p.order = p.order[1:]
	}
}

func (p *previews) drop(id int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.data[id] == nil {
		return
	}
	p.size -= len(p.data[id])
	delete(p.data, id)
	for i, other := range p.order {
		if other == id {
			p.order = append(p.order[:i:i], p.order[i+1:]...)
			break
		}
	}
}
