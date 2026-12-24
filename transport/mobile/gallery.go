// SPDX-License-Identifier: GPL-3.0-or-later

package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"sort"
	"time"

	"github.com/borje/unframeo/internal/frameo"
	"github.com/borje/unframeo/internal/frameo/pb"
)

type galleryPhoto struct {
	ID         int64 `json:"id"`
	Date       int64 `json:"date"`
	PhotoDate  int64 `json:"photoDate"`
	UploadDate int64 `json:"uploadDate"`
	Visible    bool  `json:"visible"`
}

type galleryListing struct {
	CanView   bool `json:"canView"`
	CanManage bool `json:"canManage"`
	// The frame's screen in pixels, or zero if it does not say.
	ScreenWidth  int32 `json:"screenWidth"`
	ScreenHeight int32 `json:"screenHeight"`

	Photos []galleryPhoto `json:"photos"`
}

// ListPhotos returns the frame's photo identifiers, dates, and current permissions.
func (c *Connection) ListPhotos() (string, error) {
	c.photoIDs = nil
	c.managePhotos = false
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	info, err := c.client.GetInfo(ctx)
	if err != nil {
		return "", errors.New("Could not read photo access from the frame.")
	}
	listing := galleryListing{
		CanView: frameo.Granted(info, frameo.PermissionView), CanManage: frameo.Granted(info, frameo.PermissionManage),
		Photos: []galleryPhoto{}, ScreenWidth: info.GetScreenWidth(), ScreenHeight: info.GetScreenHeight(),
	}
	if listing.CanView {
		items, err := c.client.ListMedia(ctx)
		if err != nil {
			return "", galleryError(err, "Could not load the frame's photos.")
		}
		c.photoIDs = make(map[int64]bool)
		for _, item := range items {
			if item == nil || item.GetType() != pb.MediaMetaData_Type_MEDIAMETADATA_TYPE_PICTURE || item.GetMediaId() == 0 {
				continue
			}
			id := item.GetMediaId()
			if _, listed := c.photoIDs[id]; listed {
				continue
			}
			visible := item.GetIsVisible()
			c.photoIDs[id] = visible
			photoDate, uploadDate := item.GetCaptureDate(), item.GetReceiveDate()
			date := photoDate
			if date <= 0 {
				date = uploadDate
			}
			listing.Photos = append(listing.Photos, galleryPhoto{
				ID: id, Date: date, PhotoDate: photoDate, UploadDate: uploadDate, Visible: visible,
			})
		}
		sort.SliceStable(listing.Photos, func(i, j int) bool { return listing.Photos[i].Date > listing.Photos[j].Date })
		c.managePhotos = listing.CanManage
	}
	data, err := json.Marshal(listing)
	return string(data), err
}

// RequestPhotoAccess asks the owner to approve viewing or management on the frame.
func (c *Connection) RequestPhotoAccess(manage bool) error {
	permission := frameo.PermissionView
	if manage {
		permission = frameo.PermissionManage
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	err := c.client.RequestPermission(ctx, permission)
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("The frame didn't confirm access in time. Approve the request on the frame, then tap Refresh.")
	}
	return galleryError(err, "Could not request photo access from the frame.")
}

// FetchPhoto writes either a preview or the full photo as stored on the frame.
// It returns the image MIME type for Android's save dialog.
func (c *Connection) FetchPhoto(id int64, preview bool, path string) (string, error) {
	if _, listed := c.photoIDs[id]; !listed {
		return "", errors.New("Refresh the gallery and choose a photo from the list.")
	}
	fetch := frameo.Fetch{ID: id, Attempts: 1, Timeout: 35 * time.Second, MaxBytes: c.MaxPhotoBytes}
	if preview {
		fetch.Size = frameo.SizePreview
		fetch.Timeout = 8 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), fetch.Timeout)
	defer cancel()
	photo, err := c.client.GetMedia(ctx, fetch)
	if err != nil {
		return "", galleryError(err, "Could not retrieve this photo from the frame.")
	}
	mediaType := http.DetectContentType(photo.Data)
	if mediaType == "application/octet-stream" {
		switch photo.Extension() {
		case "heic", "heif":
			mediaType = "image/heic"
		case "avif":
			mediaType = "image/avif"
		}
	}
	if err := os.WriteFile(path, photo.Data, 0o600); err != nil {
		return "", errors.New("Could not write the photo to temporary storage.")
	}
	return mediaType, nil
}

// DeletePhoto deletes just the specified, previously listed photo and waits for the frame's receipt.
func (c *Connection) DeletePhoto(id int64) error {
	return c.deletePhotos([]int64{id})
}

// DeletePhotos deletes the listed photo IDs in a single acknowledged request.
// The binding accepts a JSON array of signed 64-bit integers.
func (c *Connection) DeletePhotos(selection string) error {
	ids, err := parsePhotoSelection(selection)
	if err != nil {
		return err
	}
	return c.deletePhotos(ids)
}

func (c *Connection) deletePhotos(ids []int64) error {
	if err := c.checkManagedPhotos(ids); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := c.client.DeleteMedia(ctx, ids); err != nil {
		return galleryError(err, "The frame did not confirm deletion. Refresh the gallery to check the photos.")
	}
	for _, id := range ids {
		delete(c.photoIDs, id)
	}
	return nil
}

// SetPhotosVisible hides or shows the listed photo IDs in the frame's slideshow.
func (c *Connection) SetPhotosVisible(selection string, visible bool) error {
	ids, err := parsePhotoSelection(selection)
	if err != nil {
		return err
	}
	if err := c.checkManagedPhotos(ids); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := c.client.SetMediaVisible(ctx, ids, visible); err != nil {
		return galleryError(err, "The frame did not confirm the visibility change. Refresh the gallery to check the photos.")
	}
	for _, id := range ids {
		c.photoIDs[id] = visible
	}
	return nil
}

func parsePhotoSelection(selection string) ([]int64, error) {
	var ids []int64
	if err := json.Unmarshal([]byte(selection), &ids); err != nil || len(ids) == 0 {
		return nil, errors.New("Choose at least one photo from the gallery.")
	}
	seen := make(map[int64]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			return nil, errors.New("Select each photo only once.")
		}
		seen[id] = true
	}
	return ids, nil
}

func (c *Connection) checkManagedPhotos(ids []int64) error {
	if !c.managePhotos {
		return errors.New("Approve photo management on the frame before changing photos.")
	}
	for _, id := range ids {
		if _, listed := c.photoIDs[id]; !listed {
			return errors.New("Refresh the gallery and choose photos from the list.")
		}
	}
	return nil
}

// DisplayPhoto asks the paired frame to show one of its visible photos.
func (c *Connection) DisplayPhoto(id int64) error {
	if !c.managePhotos {
		return errors.New("Approve photo management on the frame before displaying a photo remotely.")
	}
	visible, listed := c.photoIDs[id]
	if !listed {
		return errors.New("Refresh the gallery and choose a photo from the list.")
	}
	if !visible {
		return errors.New("Choose a photo that is visible in the frame's slideshow.")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := c.client.JumpToMedia(ctx, id); err != nil {
		return errors.New("Could not send the display request to the frame.")
	}
	return nil
}

func galleryError(err error, fallback string) error {
	if err == nil {
		return nil
	}
	var refused *frameo.FrameError
	if errors.As(err, &refused) {
		switch refused.Code {
		case pb.Error_MISSING_PERMISSION, pb.Error_UNAUTHORIZED:
			return errors.New("The frame denied access. Check the permissions for this sender on the frame.")
		case pb.Error_DECLINED:
			return errors.New("The frame declined the request.")
		case pb.Error_MISSING_MEDIA_ITEM, pb.Error_NOT_FOUND:
			return errors.New("The photo is no longer available. Refresh the gallery.")
		}
	}
	return errors.New(fallback)
}
