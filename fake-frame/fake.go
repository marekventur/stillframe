// Added to Stillframe's web server by build.sh. Before the server starts, this
// replaces Frameo's relays with a fake one in this process that has two fake
// frames. Received photos are written to $FAKE_DIR. While $FAKE_DIR/offline
// exists, the frames cannot be reached.
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image/jpeg"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/borje/unframeo/internal/frameo"
	"github.com/borje/unframeo/internal/frameo/frameotest"
	"github.com/borje/unframeo/internal/frameo/pb"
	"github.com/borje/unframeo/internal/sdg/sdgtest"
	"github.com/borje/unframeo/mobile"
)

type wire struct {
	frameotest.MessageRW
	name  string
	frame *frameotest.Frame
}

var received atomic.Int64

// delay after each photo, from $FAKE_DELAY such as "500ms": a real frame is slower.
var delay, _ = time.ParseDuration(os.Getenv("FAKE_DELAY"))

func offline() bool {
	_, err := os.Stat(filepath.Join(os.Getenv("FAKE_DIR"), "offline"))
	return err == nil
}

func (w wire) Recv() ([]byte, error) {
	msg, err := w.MessageRW.Recv()
	if err != nil {
		return nil, err
	}
	if offline() {
		return nil, io.EOF
	}
	for _, p := range w.frame.Settle() {
		n := received.Add(1)
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(p.Data))
		names := w.frame.ClientNames()
		log.Printf("FAKE %s got photo %d from %q: %dx%d %d bytes caption=%q fit=%s taken=%d jpegerr=%v", w.name, n, names[len(names)-1],
			cfg.Width, cfg.Height, len(p.Data), p.Media.GetCaption(), p.Media.GetScaleType(), p.Media.GetCaptureDate(), err)
		os.WriteFile(filepath.Join(os.Getenv("FAKE_DIR"), fmt.Sprintf("photo-%03d.jpg", n)), p.Data, 0o600)
		time.Sleep(delay)
	}
	if len(msg) >= 8 && binary.BigEndian.Uint32(msg[4:8]) == frameo.TypeJumpToMedia {
		log.Printf("FAKE %s asked to show a photo now", w.name)
	}
	return msg, nil
}

// seed puts the JPEGs in $FAKE_SEED on the frame, as photos from other senders
// that arrived over the past months.
func seed(frame *frameotest.Frame) {
	every := 9 * 24 // Hours between two photos.
	if os.Getenv("FAKE_SEED_TIMES") != "" {
		every = 21
	}
	paths, _ := filepath.Glob(filepath.Join(os.Getenv("FAKE_SEED"), "*.jpg"))
	frame.Servable = map[int64]frameotest.Servable{}
	times, _ := strconv.Atoi(os.Getenv("FAKE_SEED_TIMES")) // To try thousands of photos.
	for all := paths; times > 1; times-- {
		paths = append(paths, all...)
	}
	for i, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			log.Fatal(err)
		}
		id := int64(1000+i) * int64(1-2*(i%2)) // Real ids are often negative.
		at := time.Now().Add(-time.Duration(20*24+i*every) * time.Hour).UnixMilli()
		frame.Library = append(frame.Library, &pb.MediaMetaData{MediaId: id, CaptureDate: at, ReceiveDate: at, IsVisible: true})
		frame.Servable[id] = frameotest.Servable{Data: data, Extension: "jpg", CaptureDate: at}
	}
}

func init() {
	if os.Getenv("FAKE_DIR") == "" {
		log.Fatal("this is the fake build: set FAKE_DIR")
	}
	grid, err := sdgtest.NewGrid()
	if err != nil {
		log.Fatal(err)
	}
	mobile.UseOnlyRelay(grid.Host(), grid.Port())
	for code, name := range map[string]string{"1111111111": "Fake Kitchen", "2222222222": "Fake Hall"} {
		frame := frameotest.New()
		frame.Info.Name = name
		frame.Info.HasPermissionViewPhotos, frame.Info.HasPermissionManagePhotos = false, false
		frame.AsksWhoIsCalling, frame.GrantOnRequest = true, true
		frame.PermissionType = frameo.TypeRequestPermission
		frame.ListType = frameo.TypeGetAllMediaMetaData
		frame.GetMediaType = frameo.TypeGetMedia
		frame.DeleteType = frameo.TypeDeleteMedia
		frame.VisibilityType = frameo.TypeChangeMediaVisibility
		if os.Getenv("FAKE_SEED") != "" {
			seed(frame)
		}
		_, err := grid.AddPairing(code[:len(code)-3], sdgtest.PairingDevice(code, func(err error) { log.Printf("FAKE pairing: %v", err) }),
			func(t *sdgtest.Tunnel) { frame.Serve(wire{t, name, frame}); frame.Hangup() })
		if err != nil {
			log.Fatal(err)
		}
		log.Printf("FAKE frame %q, friend code %s", name, code)
	}
	go func() {
		for range time.Tick(100 * time.Millisecond) {
			grid.RefuseCalls = offline()
		}
	}()
}
