// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"image/jpeg"
	"io"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/borje/unframeo/mobile"
)

//go:embed site/*
var assets embed.FS

const (
	maxJPEG  = 12 << 20
	idleTime = 30 * time.Second
)

var friendCode = regexp.MustCompile(`^[0-9]{7,31}$`)

type server struct {
	config string
	gate   chan struct{}
	// All relay and pairing operations run under gate. The relay allows one
	// session per identity, including when multiple browser tabs are open.
	frame  string
	conn   *mobile.Connection
	listed bool
	idle   *time.Timer
}

type photo struct {
	ID         int64 `json:"id,string"`
	Date       int64 `json:"date"`
	PhotoDate  int64 `json:"photoDate"`
	UploadDate int64 `json:"uploadDate"`
	Visible    bool  `json:"visible"`
}

func main() {
	port := flag.Int("port", 8787, "HTTP port")
	config := flag.String("config", "", "path to the web app's pairing file")
	lanIP := flag.String("lan-ip", "", "also listen on this private Wi-Fi IPv4 address")
	lanNoPassword := flag.Bool("lan-no-password", false, "allow access without a password on a trusted LAN")
	flag.Parse()
	if *config == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			log.Fatal(err)
		}
		*config = filepath.Join(dir, "Stillframe Web", "frames.json")
	}
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(*port)))
	if err != nil {
		log.Fatal(err)
	}
	s := &server{config: *config, gate: make(chan struct{}, 1)}
	host := listener.Addr().String()
	httpServer := &http.Server{
		Handler: s.routes(host), ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 60 * time.Second, IdleTimeout: 60 * time.Second,
	}
	if *lanIP != "" {
		ip := net.ParseIP(*lanIP)
		if ip.To4() == nil || !ip.IsPrivate() {
			log.Fatal("-lan-ip requires this computer's private IPv4 address")
		}
		password := os.Getenv("STILLFRAME_WEB_PASSWORD")
		if !*lanNoPassword && len(password) < 20 {
			log.Fatal("set STILLFRAME_WEB_PASSWORD to a password of at least 20 characters for Wi-Fi access")
		}
		lan, err := net.Listen("tcp4", net.JoinHostPort(ip.String(), strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)))
		if err != nil {
			log.Fatal(err)
		}
		localHandler := httpServer.Handler
		lanHost := lan.Addr().String()
		lanHandler := s.routes(lanHost)
		if !*lanNoPassword {
			lanHandler = requirePassword(lanHandler, password)
		}
		httpServer.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Choose the handler by the actual listener, not the request Host.
			if local, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr); local != nil && local.String() == lanHost {
				lanHandler.ServeHTTP(w, r)
				return
			}
			localHandler.ServeHTTP(w, r)
		})
		go func() { log.Fatal(httpServer.Serve(lan)) }()
		log.Printf("Stillframe Web is available on Wi-Fi at http://%s", lanHost)
	}
	log.Printf("Stillframe Web is running at http://%s", host)
	log.Fatal(httpServer.Serve(listener))
}

func requirePassword(next http.Handler, password string) http.Handler {
	expected := sha256.Sum256([]byte(password))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, submitted, ok := r.BasicAuth()
		actual := sha256.Sum256([]byte(submitted))
		if !ok || user != "stillframe" || subtle.ConstantTimeCompare(actual[:], expected[:]) != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="Stillframe Web", charset="UTF-8"`)
			w.Header().Set("Cache-Control", "no-store")
			http.Error(w, "Sign in to Stillframe Web.", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *server) routes(host string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/frames", s.frames)
	mux.HandleFunc("POST /api/frames", s.pair)
	mux.HandleFunc("DELETE /api/frames", s.forget)
	mux.HandleFunc("POST /api/send", s.send)
	mux.HandleFunc("GET /api/gallery", s.gallery)
	mux.HandleFunc("POST /api/gallery/access", s.access)
	mux.HandleFunc("GET /api/gallery/photo", s.fetch)
	mux.HandleFunc("POST /api/gallery/display", s.display)
	mux.HandleFunc("DELETE /api/gallery/photo", s.deletePhoto)
	site, err := fs.Sub(assets, "site")
	if err != nil {
		panic(err)
	}
	mux.Handle("GET /", http.FileServerFS(site))
	origin := http.NewCrossOriginProtection()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' blob:; object-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		if r.URL.Path == "/heic-worker.js" {
			// A worker follows the policy it was served with. Only this one
			// may run WebAssembly, and it can load nothing but its decoder.
			w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self' 'wasm-unsafe-eval'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		}
		if r.Host != host {
			http.Error(w, "Open Stillframe using its local address.", http.StatusForbidden)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
			// Require the browser app's header on every API request, including
			// reads. A different origin cannot set it without a CORS preflight.
			if r.Header.Get("X-Stillframe") != "web" || origin.Check(r) != nil {
				problem(w, http.StatusForbidden, "Open Stillframe using its local address.")
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

func (s *server) acquire(r *http.Request) bool {
	select {
	case <-r.Context().Done():
		return false
	case s.gate <- struct{}{}:
	}
	if r.Context().Err() != nil {
		<-s.gate
		return false
	}
	if s.idle != nil {
		s.idle.Stop()
		s.idle = nil
	}
	return true
}

func (s *server) release() {
	if s.conn != nil {
		var timer *time.Timer
		timer = time.AfterFunc(idleTime, func() {
			s.gate <- struct{}{}
			defer func() { <-s.gate }()
			// A new request may have reset the timer while we waited.
			if s.idle != timer {
				return
			}
			s.closeRelay()
		})
		s.idle = timer
	}
	<-s.gate
}

func (s *server) closeRelay() {
	if s.conn != nil {
		s.conn.Close()
	}
	s.conn, s.frame, s.listed = nil, "", false
	s.idle = nil
}

func (s *server) connect(frame string) error {
	if frame == "" {
		return errors.New("Choose a paired frame first.")
	}
	if s.conn != nil && s.frame == frame {
		return nil
	}
	s.closeRelay()
	conn, err := mobile.Connect(s.config, frame)
	if err == nil {
		s.conn, s.frame = conn, frame
	}
	return err
}

func (s *server) frames(w http.ResponseWriter, r *http.Request) {
	if !s.acquire(r) {
		return
	}
	defer s.release()
	frames, err := mobile.Frames(s.config)
	if err != nil {
		problem(w, http.StatusInternalServerError, err.Error())
		return
	}
	respond(w, json.RawMessage(frames))
}

func (s *server) pair(w http.ResponseWriter, r *http.Request) {
	var input struct{ Code, Name, Sender string }
	if !decode(w, r, &input) {
		return
	}
	input.Name = strings.TrimSpace(input.Name)
	input.Sender = strings.TrimSpace(input.Sender)
	if !friendCode.MatchString(input.Code) || !validName(input.Name) || !validName(input.Sender) {
		problem(w, http.StatusBadRequest, "Enter the friend code, frame name and sender name.")
		return
	}
	if !s.acquire(r) {
		return
	}
	defer s.release()
	s.closeRelay()
	s.result(w, mobile.Pair(s.config, input.Code, input.Name, input.Sender))
}

func (s *server) forget(w http.ResponseWriter, r *http.Request) {
	frame := r.URL.Query().Get("frame")
	if !validName(frame) {
		problem(w, http.StatusBadRequest, "Choose a paired frame first.")
		return
	}
	if !s.acquire(r) {
		return
	}
	defer s.release()
	if frame == s.frame {
		s.closeRelay()
	}
	s.result(w, mobile.Forget(s.config, frame))
}

func (s *server) send(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxJPEG+16<<10)
	form, err := r.MultipartReader()
	if err != nil {
		problem(w, http.StatusBadRequest, "Choose a photo to send.")
		return
	}
	// Keep uploads off the relay until the entire request has been validated.
	fields := make(map[string]string)
	var path string
	for {
		part, err := form.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			problem(w, http.StatusBadRequest, "The photo upload was incomplete.")
			return
		}
		name := part.FormName()
		if name == "photo" && path == "" {
			file, err := os.CreateTemp("", "stillframe-send-*.jpg")
			if err != nil {
				problem(w, http.StatusInternalServerError, "Could not open temporary photo storage.")
				return
			}
			path = file.Name()
			defer os.Remove(path)
			written, copyErr := io.Copy(file, io.LimitReader(part, maxJPEG+1))
			closeErr := file.Close()
			if copyErr != nil || closeErr != nil || written > maxJPEG {
				problem(w, http.StatusBadRequest, "The JPEG could not be saved or exceeds 12 MB.")
				return
			}
			continue
		}
		_, duplicate := fields[name]
		if duplicate || (name != "frame" && name != "caption" && name != "fit" && name != "photoDate") {
			problem(w, http.StatusBadRequest, "Unexpected photo upload field.")
			return
		}
		field, err := io.ReadAll(io.LimitReader(part, 1025))
		if err != nil || len(field) > 1024 || !utf8.Valid(field) {
			problem(w, http.StatusBadRequest, "Invalid photo upload field.")
			return
		}
		fields[name] = string(field)
	}
	if !isFrameJPEG(path) || utf8.RuneCountInString(fields["caption"]) > 200 {
		problem(w, http.StatusBadRequest, "Choose a JPEG up to 2560 pixels and a caption up to 200 characters.")
		return
	}
	var captureDate int64
	if value, present := fields["photoDate"]; present {
		captureDate, err = strconv.ParseInt(value, 10, 64)
		if err != nil || captureDate < 0 || captureDate > 253402300799999 {
			problem(w, http.StatusBadRequest, "The photo has an invalid capture date.")
			return
		}
	}
	if !s.acquire(r) {
		return
	}
	defer s.release()
	if err := s.connect(fields["frame"]); err != nil {
		s.result(w, err)
		return
	}
	if err := s.conn.SendWithCaptureDate(path, fields["caption"], fields["fit"] == "true", captureDate); err != nil {
		s.closeRelay()
		problem(w, http.StatusBadGateway, err.Error())
		return
	}
	respond(w, nil)
}

func isFrameJPEG(path string) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	info, err := jpeg.DecodeConfig(file)
	return err == nil && info.Width > 0 && info.Height > 0 && max(info.Width, info.Height) <= 2560
}

func (s *server) gallery(w http.ResponseWriter, r *http.Request) {
	if !s.acquire(r) {
		return
	}
	defer s.release()
	if err := s.connect(r.URL.Query().Get("frame")); err != nil {
		s.result(w, err)
		return
	}
	data, err := s.conn.ListPhotos()
	s.listed = err == nil
	if err != nil {
		s.closeRelay()
		s.result(w, err)
		return
	}
	// Keep identifiers as strings in JavaScript, including IDs above 2^53.
	var raw struct {
		CanView, CanManage bool
		Photos             []struct {
			ID, Date, PhotoDate, UploadDate int64
			Visible                         bool
		}
	}
	if err := json.Unmarshal([]byte(data), &raw); err != nil {
		problem(w, http.StatusInternalServerError, "Could not read the gallery response.")
		return
	}
	photos := make([]photo, 0, len(raw.Photos))
	for _, p := range raw.Photos {
		photos = append(photos, photo{
			ID: p.ID, Date: p.Date, PhotoDate: p.PhotoDate, UploadDate: p.UploadDate, Visible: p.Visible,
		})
	}
	respond(w, struct {
		CanView   bool    `json:"canView"`
		CanManage bool    `json:"canManage"`
		Photos    []photo `json:"photos"`
	}{raw.CanView, raw.CanManage, photos})
}

func (s *server) access(w http.ResponseWriter, r *http.Request) {
	var input struct{ Manage bool }
	if !decode(w, r, &input) || !s.acquire(r) {
		return
	}
	defer s.release()
	if err := s.connect(r.URL.Query().Get("frame")); err != nil {
		s.result(w, err)
		return
	}
	s.listed = false
	s.result(w, s.conn.RequestPhotoAccess(input.Manage))
}

func (s *server) withPhoto(w http.ResponseWriter, r *http.Request, action func(int64)) {
	id, err := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
	if err != nil || id == 0 {
		problem(w, http.StatusBadRequest, "Choose a photo from the gallery.")
		return
	}
	if !s.acquire(r) {
		return
	}
	defer s.release()
	err = s.connect(r.URL.Query().Get("frame"))
	if err == nil && !s.listed {
		_, err = s.conn.ListPhotos()
		s.listed = err == nil
	}
	if err != nil {
		s.closeRelay()
		s.result(w, err)
		return
	}
	action(id)
}

func (s *server) fetch(w http.ResponseWriter, r *http.Request) {
	s.withPhoto(w, r, func(id int64) {
		file, err := os.CreateTemp("", "stillframe-gallery-*")
		if err != nil {
			problem(w, http.StatusInternalServerError, "Could not open temporary photo storage.")
			return
		}
		path := file.Name()
		file.Close()
		defer os.Remove(path)
		preview := r.URL.Query().Get("preview") == "true"
		contentType, err := s.conn.FetchPhoto(id, preview, path)
		if err != nil {
			s.result(w, err)
			return
		}
		w.Header().Set("Content-Type", contentType)
		if !preview {
			ext := map[string]string{"image/jpeg": ".jpg", "image/png": ".png", "image/gif": ".gif", "image/webp": ".webp", "image/heic": ".heic", "image/avif": ".avif", "image/bmp": ".bmp"}[contentType]
			if ext == "" {
				ext = ".bin"
			}
			w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": "stillframe-" + strconv.FormatInt(id, 10) + ext}))
		}
		http.ServeFile(w, r, path)
	})
}

func (s *server) display(w http.ResponseWriter, r *http.Request) {
	s.withPhoto(w, r, func(id int64) { s.result(w, s.conn.DisplayPhoto(id)) })
}

func (s *server) deletePhoto(w http.ResponseWriter, r *http.Request) {
	s.withPhoto(w, r, func(id int64) { s.result(w, s.conn.DeletePhoto(id)) })
}

func validName(name string) bool { return name != "" && utf8.RuneCountInString(name) <= 80 }

func decode(w http.ResponseWriter, r *http.Request, input any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(input); err != nil || d.Decode(new(any)) != io.EOF {
		problem(w, http.StatusBadRequest, "Invalid request.")
		return false
	}
	return true
}

func (s *server) result(w http.ResponseWriter, err error) {
	if err != nil {
		problem(w, http.StatusBadGateway, err.Error())
		return
	}
	respond(w, nil)
}

func respond(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(value)
}

func problem(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": message})
}
