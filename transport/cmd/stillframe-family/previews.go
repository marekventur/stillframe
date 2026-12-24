// SPDX-License-Identifier: GPL-3.0-or-later

package main

import "sync"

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
