// SPDX-License-Identifier: GPL-3.0-or-later

// Package mobile binds the photo-sending part of Unframeo to the Android app.
package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/borje/unframeo/internal/config"
	"github.com/borje/unframeo/internal/frameo"
	"github.com/borje/unframeo/internal/sdg"
)

type relay struct {
	endpoints []sdg.Endpoint
	keys      []sdg.Key
}

var production = relay{sdg.FrameoServers, []sdg.Key{sdg.FrameoServerKey}}

func (r relay) dial(ctx context.Context, cfg *config.Config) (*sdg.Grid, error) {
	identity, err := cfg.Identity()
	if err != nil {
		return nil, err
	}
	// Concurrent registrations of one key can cause a relay to disconnect
	// the first session. Try the configured servers with one session at a time.
	for _, endpoint := range r.endpoints {
		if ctx.Err() != nil {
			break
		}
		attempt, cancel := context.WithTimeout(ctx, 7*time.Second)
		grid, err := sdg.Dial(attempt, []sdg.Endpoint{endpoint}, identity, &sdg.Options{ServerKeys: r.keys})
		cancel()
		if err == nil {
			return grid, nil
		}
	}
	return nil, errors.New("Could not reach the Frameo relay. Check your internet connection and try again.")
}

// Frames returns a JSON array of the local display names of paired frames.
func Frames(path string) (string, error) {
	cfg, err := config.Load(path)
	if errors.Is(err, os.ErrNotExist) {
		return "[]", nil
	}
	if err != nil {
		return "", errors.New("Could not read the saved frame list.")
	}
	names := cfg.Names()
	if len(names) == 0 {
		return "[]", nil
	}
	data, err := json.Marshal(names)
	return string(data), err
}

// Pair uses the code shown by the person with physical access to the frame.
func Pair(path, code, name, sender string) error {
	return production.pair(path, code, name, sender)
}

func (r relay) pair(path, code, name, sender string) error {
	if strings.TrimSpace(name) == "" || strings.TrimSpace(sender) == "" {
		return errors.New("Enter both a frame name and your sender name.")
	}
	_, err := r.pairWithNames(path, code, name, sender)
	return err
}

// PairWithNames accepts optional names and returns the actual saved frame name.
func PairWithNames(path, code, name, sender string) (string, error) {
	return production.pairWithNames(path, code, name, sender)
}

func (r relay) pairWithNames(path, code, name, sender string) (string, error) {
	name, sender = strings.TrimSpace(name), strings.TrimSpace(sender)
	cfg, err := config.Load(path)
	if errors.Is(err, os.ErrNotExist) {
		cfg, _, err = config.Create(path)
	}
	if err != nil {
		return "", errors.New("Could not open the app's pairing storage.")
	}
	if _, exists := cfg.Frames[name]; exists {
		return "", errors.New("A paired frame already uses that name. Choose a different name or forget the old pairing.")
	}
	sender = resolvedSender(cfg, sender)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	grid, err := r.dial(ctx, cfg)
	if err != nil {
		return "", err
	}
	defer grid.Close()
	peer, err := grid.Pair(ctx, code)
	switch {
	case errors.Is(err, sdg.ErrBadOTP), errors.Is(err, sdg.ErrPairingFailed), errors.Is(err, sdg.ErrRefused):
		return "", errors.New("The friend code was declined. Generate a fresh code on the frame and try again.")
	case errors.Is(err, sdg.ErrPeerTimeout), errors.Is(err, context.DeadlineExceeded):
		return "", errors.New("The frame did not answer the pairing request. Check its Wi-Fi connection and try again.")
	case err != nil:
		return "", fmt.Errorf("Pairing could not finish. %w", err)
	}
	if name == "" {
		name = automaticFrameName(ctx, grid, cfg, peer, sender)
	}
	cfg.ClientName = sender
	saved, err := cfg.AddFrame(name, peer)
	if err != nil {
		return "", errors.New("The frame accepted the code, but the app could not save the pairing.")
	}
	return saved, nil
}

func resolvedSender(cfg *config.Config, sender string) string {
	if sender != "" {
		return sender
	}
	if saved := strings.TrimSpace(cfg.ClientName); len(cfg.Frames) > 0 && saved != "" {
		return saved
	}
	return "Stillframe"
}

func automaticFrameName(ctx context.Context, grid *sdg.Grid, cfg *config.Config, id sdg.PeerID, sender string) string {
	for name, frame := range cfg.Frames {
		if frame.PeerID == id.String() {
			return name
		}
	}
	// A name lookup is optional. Preserve the pairing if the frame is slow
	// to open a photo session after accepting its friend code.
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	peer, err := grid.Connect(ctx, id, sdg.FrameoProtocol)
	if err != nil {
		return ""
	}
	client := frameo.NewClient(peer, &frameo.Options{Name: sender})
	defer client.Close()
	info, err := client.GetInfo(ctx)
	if err != nil {
		return ""
	}
	name := strings.Join(strings.FieldsFunc(info.GetName(), func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r)
	}), " ")
	runes := []rune(name)
	if len(runes) > 60 {
		name = strings.TrimSpace(string(runes[:60]))
	}
	if name == "" {
		return ""
	}
	if _, exists := cfg.Frames[name]; !exists {
		return name
	}
	for i := 2; ; i++ {
		candidate := fmt.Sprintf("%s (%d)", name, i)
		if _, exists := cfg.Frames[candidate]; !exists {
			return candidate
		}
	}
}

// UpdateNames edits the local frame label and the sender name in a single write.
func UpdateNames(path, current, name, sender string) error {
	cfg, err := config.Load(path)
	if err != nil {
		return errors.New("Could not read the saved frame list.")
	}
	frame, exists := cfg.Frames[current]
	if !exists {
		return errors.New("Choose a paired frame first.")
	}
	name, sender = strings.TrimSpace(name), strings.TrimSpace(sender)
	if name == "" {
		name = current
	}
	if name != current {
		if _, taken := cfg.Frames[name]; taken {
			return errors.New("A paired frame already uses that name.")
		}
		delete(cfg.Frames, current)
		frame.Name = name
		cfg.Frames[name] = frame
		if cfg.DefaultFrame == current {
			cfg.DefaultFrame = name
		}
	}
	cfg.ClientName = resolvedSender(cfg, sender)
	if err := cfg.Save(); err != nil {
		return errors.New("Could not save the new names.")
	}
	return nil
}

// Forget removes the local entry. The frame owner can remove the friend on the frame itself.
func Forget(path, name string) error {
	cfg, err := config.Load(path)
	if err != nil {
		return errors.New("Could not read the saved frame list.")
	}
	if err := cfg.RemoveFrame(name); err != nil {
		return errors.New("Could not remove that saved frame.")
	}
	return nil
}

// Connection is a serial photo transfer session with a paired frame.
type Connection struct {
	// MaxPhotoBytes makes FetchPhoto refuse larger files. Zero: no own limit.
	MaxPhotoBytes int

	client       *frameo.Client
	grid         *sdg.Grid
	photoIDs     map[int64]bool // Media ID to slideshow visibility.
	managePhotos bool
}

// Connect opens a session through Frameo's relay, including when the frame is elsewhere.
func Connect(path, name string) (*Connection, error) {
	return production.connect(path, name)
}

func (r relay) connect(path, name string) (*Connection, error) {
	cfg, err := config.Load(path)
	if err != nil {
		return nil, errors.New("Could not read the saved frame list.")
	}
	_, peerID, err := cfg.Resolve(name)
	if err != nil {
		return nil, errors.New("Choose a paired frame first.")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	grid, err := r.dial(ctx, cfg)
	if err != nil {
		return nil, err
	}
	peer, err := grid.Connect(ctx, peerID, sdg.FrameoProtocol)
	if err != nil {
		grid.Close()
		if errors.Is(err, sdg.ErrRefused) {
			return nil, errors.New("The frame refused the connection. Check that this sender is still listed on the frame.")
		}
		return nil, errors.New("The frame could not be reached. Check that it is on and connected to Wi-Fi.")
	}
	client := frameo.NewClient(peer, &frameo.Options{Name: cfg.Name()})
	return &Connection{client: client, grid: grid}, nil
}

// Send waits for the frame to acknowledge the JPEG before returning successfully.
func (c *Connection) Send(path, caption string, fit bool) error {
	return c.sendPhoto(frameo.Photo{Path: path, Extension: "jpg", Caption: caption, Fit: fit})
}

// SendWithCaptureDate sends a known capture time in epoch milliseconds. A zero
// date leaves capture time unset, including for a JPEG written to a new file.
func (c *Connection) SendWithCaptureDate(path, caption string, fit bool, captureDate int64) error {
	photo := frameo.Photo{Path: path, Extension: "jpg", Caption: caption, Fit: fit, SkipFileTime: true}
	if captureDate > 0 {
		photo.Taken = time.UnixMilli(captureDate)
	}
	return c.sendPhoto(photo)
}

// SendWithID is SendWithCaptureDate for a caller that chooses the photo's id, so
// that it can find the photo in the frame's list later. Never reuse an id.
func (c *Connection) SendWithID(id int64, path, caption string, fit bool, captureDate int64) error {
	photo := frameo.Photo{ID: id, Path: path, Extension: "jpg", Caption: caption, Fit: fit, SkipFileTime: true}
	if captureDate > 0 {
		photo.Taken = time.UnixMilli(captureDate)
	}
	return c.sendPhoto(photo)
}

func (c *Connection) sendPhoto(photo frameo.Photo) error {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	_, err := c.client.SendPhoto(ctx, photo)
	if err != nil {
		return errors.New("The frame did not confirm this photo. Check the frame before sending it again.")
	}
	return nil
}

// Close releases the peer and relay connections.
func (c *Connection) Close() {
	c.client.Close()
	c.grid.Close()
}
