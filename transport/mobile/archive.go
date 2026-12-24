// SPDX-License-Identifier: GPL-3.0-or-later

package mobile

import (
	"context"
	"errors"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/borje/unframeo/internal/frameo"
	"github.com/borje/unframeo/internal/frameo/pb"
)

// ArchiveItem is one entry of the frame's list, of any type.
type ArchiveItem struct {
	ID       int64  `json:"id,string"`
	Type     string `json:"type"`     // picture, video or greeting.
	Taken    int64  `json:"taken"`    // Milliseconds since 1970, or 0.
	Received int64  `json:"received"` // The same.
	Visible  bool   `json:"visible"`
}

// Original is a file as the frame stores it, with everything the frame says about it.
type Original struct {
	Data, Thumbnail []byte
	Extension       string
	Caption         string
	Taken           int64
	Width, Height   int
	// Header is the frame's whole description as it was sent (pb.Media),
	// including any fields that are not understood yet.
	Header []byte
}

// ListAll returns the frame's whole list, also videos, greetings and hidden photos.
func (c *Connection) ListAll() ([]ArchiveItem, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	list, err := c.client.ListMedia(ctx)
	if err != nil {
		return nil, galleryError(err, "Could not load the frame's photos.")
	}
	var items []ArchiveItem
	for _, m := range list {
		if m.GetMediaId() == 0 {
			continue
		}
		kind := "other"
		switch m.GetType() {
		case pb.MediaMetaData_Type_MEDIAMETADATA_TYPE_PICTURE:
			kind = "picture"
		case pb.MediaMetaData_Type_MEDIAMETADATA_TYPE_VIDEO:
			kind = "video"
		case pb.MediaMetaData_Type_MEDIAMETADATA_TYPE_GREETING:
			kind = "greeting"
		}
		items = append(items, ArchiveItem{
			ID: m.GetMediaId(), Type: kind, Taken: m.GetCaptureDate(), Received: m.GetReceiveDate(), Visible: m.GetIsVisible(),
		})
	}
	return items, nil
}

// ErrTooLarge is in the error for a file over maxBytes.
var ErrTooLarge = frameo.ErrTooLarge

// FetchOriginal reads one file from the frame, refusing anything over maxBytes.
func (c *Connection) FetchOriginal(id int64, maxBytes int, timeout time.Duration) (*Original, error) {
	if id == 0 {
		return nil, errors.New("Choose a photo from the list.")
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	got, err := c.client.GetMedia(ctx, frameo.Fetch{ID: id, Attempts: 1, Timeout: timeout, MaxBytes: maxBytes})
	if err != nil {
		return nil, err
	}
	header, err := proto.Marshal(got.Media)
	if err != nil {
		return nil, err
	}
	return &Original{
		Data: got.Data, Thumbnail: got.Thumbnail, Extension: got.Extension(), Caption: got.Media.GetCaption(),
		Taken: got.Media.GetCaptureDate(), Width: got.Width, Height: got.Height, Header: header,
	}, nil
}
