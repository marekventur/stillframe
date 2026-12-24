// Added to package frameotest by build.sh: the upstream fake frame records what
// it receives; this puts it on show too, so the gallery behaves like a frame.
package frameotest

import (
	"os"
	"time"

	"github.com/borje/unframeo/internal/frameo/pb"
)

// Settle moves received photos into the library and removes deleted ones. It
// returns the photos that were new.
func (f *Frame) Settle() []Photo {
	f.mu.Lock()
	defer f.mu.Unlock()
	fresh := f.photos
	f.photos = nil
	if f.Servable == nil {
		f.Servable = map[int64]Servable{}
	}
	for _, p := range fresh {
		id := p.Media.GetId() // Unframeo's notes say a real frame keeps the sender's id.
		if os.Getenv("FAKE_NEW_IDS") != "" {
			id = time.Now().UnixNano()
		}
		f.Library = append(f.Library, &pb.MediaMetaData{
			MediaId: id, CaptureDate: p.Media.GetCaptureDate(), ReceiveDate: time.Now().UnixMilli(), IsVisible: true,
		})
		f.Servable[id] = Servable{Data: p.Data, Extension: p.Media.GetFileExtension(), CaptureDate: p.Media.GetCaptureDate()}
	}
	for _, id := range f.deleted {
		delete(f.Servable, id)
		for i, m := range f.Library {
			if m.GetMediaId() == id {
				f.Library = append(f.Library[:i], f.Library[i+1:]...)
				break
			}
		}
	}
	f.deleted = nil
	return fresh
}

// Hangup forgets a half-received photo when the connection ends. Upstream's fake
// keeps it and then mixes it into the next one.
func (f *Frame) Hangup() {
	f.Settle()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.partial, f.multi = map[int64]*transfer{}, map[int64]*multipart{}
}
