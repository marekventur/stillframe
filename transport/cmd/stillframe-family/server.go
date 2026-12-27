// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"html"
	"image/jpeg"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/borje/unframeo/mobile"
)

const (
	loginCookie  = "__Host-rahmen"
	personCookie = "__Host-rahmen-wer"

	maxJPEG    = 12 << 20
	maxSide    = 2560
	maxCaption = 200
	maxDate    = 253402300799999 // The end of the year 9999.
)

var friendCode = regexp.MustCompile(`^[0-9]{7,31}$`)

type server struct {
	host     string
	site     fs.FS
	auth     *auth
	setup    bool
	people   map[string]*person
	order    []*person
	viewer   *person
	sent     *sentPhotos
	uploads  chan struct{}
	previews *previews
	// Small photos wait here, so that only one at a time queues for the frame
	// and sending, listing and large photos are not stuck behind a gallery.
	previewLane chan struct{}
	captions    captions
	archive     *archive     // Or nil.
	lastUse     atomic.Int64 // By somebody who is logged in; nanoseconds since 1970.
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

// frameProblem reports a failure at the frame. The details are in English and
// go to the log; the page gets what the person can do about it.
func frameProblem(w http.ResponseWriter, who *person, err error, message string) {
	log.Printf("%s: %v", who.ID, err)
	problem(w, http.StatusBadGateway, message)
}

// ---------- Login ----------

func (s *server) loggedIn(r *http.Request) bool {
	cookie, err := r.Cookie(loginCookie)
	return err == nil && s.auth.cookieValid(cookie.Value)
}

func setCookie(w http.ResponseWriter, name, value string, age int) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: value, Path: "/", MaxAge: age, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
}

func (s *server) loginPage(w http.ResponseWriter, status int, message string) {
	page, err := fs.ReadFile(s.site, "login.html")
	if err != nil {
		http.Error(w, "login page missing", http.StatusInternalServerError)
		return
	}
	if message != "" {
		message = `<p class="error" role="alert">` + html.EscapeString(message) + `</p>`
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	w.Write(bytes.Replace(page, []byte("<!--message-->"), []byte(message), 1))
}

// clientAddress is the visitor as Caddy saw them. Caddy replaces whatever the
// visitor put in this header, and only Caddy can reach this port from outside.
func clientAddress(r *http.Request) string {
	forwarded := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
	if last := strings.TrimSpace(forwarded[len(forwarded)-1]); last != "" {
		return last
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	return host
}

const wrongPassword = "Das Passwort stimmt nicht. Achte auf Groß- und Kleinschreibung."

func (s *server) login(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := r.ParseForm(); err != nil {
		s.loginPage(w, http.StatusBadRequest, "Das hat nicht geklappt. Bitte versuche es noch einmal.")
		return
	}
	password := r.PostForm.Get("password")
	// Bots post junk to every site. Counted as guesses, it would close the login
	// for the family. No hash is ever made of a password this short.
	switch n := len(strings.TrimSpace(password)); {
	case n == 0:
		s.loginPage(w, http.StatusBadRequest, "Bitte gib das Passwort ein.")
		return
	case n < minPassword:
		s.loginPage(w, http.StatusUnauthorized, wrongPassword)
		return
	}
	address := clientAddress(r)
	switch s.auth.login(address, password) {
	case loginOK:
		setCookie(w, loginCookie, s.auth.makeCookie(), int(cookieAge.Seconds()))
		http.Redirect(w, r, "/", http.StatusSeeOther)
	case loginWrong:
		log.Printf("login: wrong password from %s", address)
		s.loginPage(w, http.StatusUnauthorized, wrongPassword)
	case loginBlocked:
		log.Printf("login: blocked %s, too many failures", address)
		s.loginPage(w, http.StatusTooManyRequests, "Zu viele Versuche. Bitte warte 15 Minuten und versuche es noch einmal.")
	case loginClosed:
		log.Print("login: closed to everyone, too many failures in 24 hours")
		s.loginPage(w, http.StatusTooManyRequests, "Die Anmeldung ist wegen zu vieler Fehlversuche gesperrt. Bitte versuche es morgen noch einmal.")
	}
}

func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	setCookie(w, loginCookie, "", -1)
	setCookie(w, personCookie, "", -1)
	w.Header().Set("Clear-Site-Data", `"cache"`) // Small copies of the photos.
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// ---------- Who is using this device ----------

func (s *server) current(r *http.Request) *person {
	cookie, err := r.Cookie(personCookie)
	if err != nil {
		return nil
	}
	return s.people[cookie.Value]
}

func (s *server) status(w http.ResponseWriter, r *http.Request) {
	type entry struct {
		member
		Paired bool `json:"paired"`
		Viewer bool `json:"viewer"`
	}
	people := make([]entry, len(s.order))
	for i, p := range s.order {
		people[i] = entry{p.member, p.paired(), p == s.viewer}
	}
	id := ""
	if p := s.current(r); p != nil {
		id = p.ID
	}
	respond(w, map[string]any{"people": people, "person": id})
}

func decode(w http.ResponseWriter, r *http.Request, into any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := json.NewDecoder(r.Body).Decode(into); err != nil {
		problem(w, http.StatusBadRequest, "Die Anfrage war unvollständig.")
		return false
	}
	return true
}

func (s *server) choose(w http.ResponseWriter, r *http.Request) {
	var input struct{ ID string }
	if !decode(w, r, &input) {
		return
	}
	if s.people[input.ID] == nil {
		problem(w, http.StatusBadRequest, "Diesen Namen gibt es nicht. Bitte lade die Seite neu.")
		return
	}
	setCookie(w, personCookie, input.ID, int(cookieAge.Seconds()))
	respond(w, map[string]bool{"ok": true})
}

// ---------- Sending ----------

// readUpload saves the photo to a temporary file, which the caller removes.
func readUpload(r *http.Request) (path string, fields map[string]string, err error) {
	form, err := r.MultipartReader()
	if err != nil {
		return "", nil, err
	}
	fields = map[string]string{}
	for {
		part, err := form.NextPart()
		if errors.Is(err, io.EOF) {
			return path, fields, nil
		}
		if err != nil {
			return path, nil, err
		}
		switch name := part.FormName(); name {
		case "photo":
			if path != "" {
				return path, nil, errors.New("two photos in one upload")
			}
			file, err := os.CreateTemp("", "family-send-*.jpg")
			if err != nil {
				return "", nil, err
			}
			path = file.Name()
			_, err = io.Copy(file, part) // The body is limited as a whole.
			if closeErr := file.Close(); err == nil {
				err = closeErr
			}
			if err != nil {
				return path, nil, err
			}
		case "caption", "fit", "photoDate":
			value, err := io.ReadAll(io.LimitReader(part, 1025))
			if err != nil || len(value) > 1024 || !utf8.Valid(value) {
				return path, nil, errors.New("bad field " + name)
			}
			fields[name] = string(value)
		default:
			return path, nil, errors.New("unexpected field")
		}
	}
}

// jpegSize returns zeros for anything but a JPEG small enough for the frame.
func jpegSize(path string) (width, height int) {
	file, err := os.Open(path)
	if err != nil {
		return 0, 0
	}
	defer file.Close()
	info, err := jpeg.DecodeConfig(file)
	if err != nil || info.Width > maxSide || info.Height > maxSide {
		return 0, 0
	}
	return info.Width, info.Height
}

// newPhotoID picks an id no other sender will: the Frameo app uses the time.
func newPhotoID() int64 {
	var b [8]byte
	rand.Read(b[:])
	return int64(binary.BigEndian.Uint64(b[:])>>2 | 1<<61)
}

func (s *server) send(w http.ResponseWriter, r *http.Request) {
	p := s.current(r)
	if p == nil {
		problem(w, http.StatusBadRequest, "Bitte wähle zuerst deinen Namen aus.")
		return
	}
	if !p.paired() {
		problem(w, http.StatusConflict, "„"+p.Name+"“ ist noch nicht mit dem Bilderrahmen verbunden. Bitte sag "+s.viewer.Name+" Bescheid.")
		return
	}
	select {
	case s.uploads <- struct{}{}:
		defer func() { <-s.uploads }()
	case <-r.Context().Done():
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxJPEG+16<<10)
	path, fields, err := readUpload(r)
	if path != "" {
		defer os.Remove(path)
	}
	date := int64(0)
	if err == nil && fields["photoDate"] != "" {
		date, err = strconv.ParseInt(fields["photoDate"], 10, 64)
	}
	width, height := jpegSize(path)
	if err != nil || date < 0 || date > maxDate || utf8.RuneCountInString(fields["caption"]) > maxCaption || width < 1 || height < 1 {
		problem(w, http.StatusBadRequest, "Das Foto ist nicht richtig angekommen. Bitte versuche es noch einmal.")
		return
	}
	if !p.acquire(r.Context()) {
		return
	}
	defer p.release()
	if err := p.connect(); err != nil {
		frameProblem(w, p, err, "Der Bilderrahmen ist gerade nicht erreichbar.")
		return
	}
	// Noted before sending: if only the confirmation gets lost, the photo is on
	// the frame and its sender can still delete it.
	id := newPhotoID()
	if err := s.sent.add(id, sentPhoto{By: p.ID, Caption: fields["caption"], Width: width, Height: height}); err != nil {
		log.Printf("could not note who sent a photo: %v", err)
	}
	if err := p.conn.SendWithID(id, path, fields["caption"], fields["fit"] == "true", date); err != nil {
		p.close()
		log.Printf("%s: photo %d: %v", p.ID, id, err)
		// It may or may not have arrived. The page looks for the id in the
		// frame's list before it bothers anybody.
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		json.NewEncoder(w).Encode(map[string]string{
			"error": "Bei einem Foto ist unklar, ob es angekommen ist.", "unconfirmed": strconv.FormatInt(id, 10),
		})
		return
	}
	respond(w, map[string]bool{"ok": true})
}

// ---------- The frame's photos ----------

const viewProblem = "Der Bilderrahmen ist gerade nicht erreichbar. Ist er eingeschaltet und im WLAN?"

func (s *server) photos(w http.ResponseWriter, r *http.Request) {
	type photo struct {
		ID         int64  `json:"id,string"`
		UploadDate int64  `json:"uploadDate"`
		By         string `json:"by"`
		Mine       bool   `json:"mine"`
		Caption    string `json:"caption"`
		Width      int    `json:"width"`
		Height     int    `json:"height"`
	}
	v := s.viewer
	if !v.paired() {
		respond(w, map[string]any{"canView": false, "photos": []photo{}})
		return
	}
	if !v.acquire(r.Context()) {
		return
	}
	l, err := v.list()
	v.release()
	offline := err != nil
	if offline {
		if l = s.archivedList(); l == nil {
			frameProblem(w, v, err, viewProblem)
			return
		}
		log.Printf("%s: showing the archive: %v", v.ID, err)
	}
	me := s.current(r)
	photos := []photo{}
	for _, p := range l.Photos {
		if !p.Visible { // Hidden on the frame, so somebody put it away.
			continue
		}
		entry := photo{ID: p.ID, UploadDate: p.UploadDate}
		if entry.UploadDate <= 0 { // Some frames do not say when a photo arrived.
			entry.UploadDate = p.PhotoDate
		}
		sent := s.sent.get(p.ID)
		if by := s.people[sent.By]; by != nil {
			entry.By, entry.Mine = by.Name, by == me
			entry.Caption, entry.Width, entry.Height = sent.Caption, sent.Width, sent.Height
		}
		if entry.Caption == "" {
			entry.Caption = s.captions.get(p.ID)
		}
		photos = append(photos, entry)
	}
	respond(w, map[string]any{
		"canView": l.CanView, "canDelete": l.CanManage, "photos": photos, "offline": offline,
		"screen": [2]int{l.ScreenWidth, l.ScreenHeight},
	})
}

// archivedList is the frame's list as of the last archive round, or nil.
func (s *server) archivedList() *listing {
	if s.archive == nil {
		return nil
	}
	items := s.archive.listing()
	if len(items) == 0 {
		return nil
	}
	l := &listing{CanView: true}
	for _, item := range items {
		l.Photos = append(l.Photos, listedPhoto{ID: item.ID, PhotoDate: item.Taken, UploadDate: item.Received, Visible: item.Visible})
	}
	return l
}

func photoID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id == 0 {
		problem(w, http.StatusBadRequest, "Dieses Foto gibt es nicht.")
		return 0, false
	}
	return id, true
}

func (s *server) photo(w http.ResponseWriter, r *http.Request) {
	id, ok := photoID(w, r)
	if !ok {
		return
	}
	preview := r.URL.Query().Has("klein")
	data := []byte(nil)
	if preview {
		data = s.previews.get(id)
	} else if file := s.fromArchive(id); file != nil {
		defer file.Close()
		start := make([]byte, 512)
		n, _ := io.ReadFull(file, start)
		w.Header().Set("Content-Type", imageType(start[:n]))
		http.ServeContent(w, r, "", time.Time{}, file) // Not through memory.
		return
	}
	if data == nil {
		if preview {
			select {
			case s.previewLane <- struct{}{}:
				defer func() { <-s.previewLane }()
			case <-r.Context().Done():
				return
			}
		}
		var err error
		if preview {
			data = s.archivedPreview(id)
		}
		if data != nil {
			// No need to ask the frame, which is slow and may be off.
		} else if data, err = s.fetch(r, id, preview); err != nil {
			frameProblem(w, s.viewer, err, "Dieses Foto kann gerade nicht geladen werden.")
			return
		}
		if data == nil { // The visitor has gone.
			return
		}
		if preview {
			s.previews.put(id, data)
		}
	}
	w.Header().Set("Content-Type", imageType(data))
	if preview {
		w.Header().Set("Cache-Control", "private, max-age=604800, immutable")
	}
	w.Write(data)
}

// imageType: anyone paired with the frame can put a file there. Only show images.
func imageType(data []byte) string {
	if kind := http.DetectContentType(data); strings.HasPrefix(kind, "image/") {
		return kind
	}
	return "application/octet-stream"
}

// fromArchive returns nil when the frame has to be asked.
func (s *server) fromArchive(id int64) *os.File {
	if s.archive == nil {
		return nil
	}
	file, err := s.archive.photo(id)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("archive: photo %d: %v", id, err)
		}
		return nil
	}
	return file
}

func (s *server) archivedPreview(id int64) []byte {
	file := s.fromArchive(id)
	if file == nil {
		return nil
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err == nil {
		data, err = shrink(data)
	}
	if err != nil {
		log.Printf("archive: preview of %d: %v", id, err)
		return nil
	}
	return data
}

func (s *server) fetch(r *http.Request, id int64, preview bool) ([]byte, error) {
	v := s.viewer
	if !v.acquire(r.Context()) {
		return nil, nil
	}
	defer v.release()
	file, err := os.CreateTemp("", "family-photo-*")
	if err != nil {
		return nil, err
	}
	file.Close()
	defer os.Remove(file.Name())
	for {
		reused := v.conn != nil
		err := v.listOnce()
		if err == nil {
			_, err = v.conn.FetchPhoto(id, preview, file.Name())
		}
		if err == nil {
			break
		}
		// The session may have gone stale while idle: once more in a new one.
		v.close()
		if !reused {
			return nil, err
		}
	}
	return os.ReadFile(file.Name())
}

func (s *server) deletePhoto(w http.ResponseWriter, r *http.Request) {
	id, ok := photoID(w, r)
	if !ok {
		return
	}
	me := s.current(r)
	if me == nil || s.sent.get(id).By != me.ID {
		problem(w, http.StatusForbidden, "Du kannst nur Fotos löschen, die du selbst geschickt hast.")
		return
	}
	v := s.viewer
	if !v.acquire(r.Context()) {
		return
	}
	defer v.release()
	err := v.listOnce()
	if err == nil {
		err = v.conn.DeletePhoto(id)
	}
	if err != nil {
		v.close()
		frameProblem(w, v, err, "Das Foto konnte nicht gelöscht werden. Bitte versuche es später noch einmal.")
		return
	}
	log.Printf("%s deleted photo %d", me.ID, id)
	s.previews.drop(id)
	if s.archive != nil {
		if err := s.archive.deleted(id); err != nil {
			log.Printf("archive: could not take a deleted photo off the list: %v", err)
		}
	}
	if err := s.sent.forget(id); err != nil {
		log.Printf("could not forget a deleted photo: %v", err)
	}
	respond(w, map[string]bool{"ok": true})
}

// ---------- Setup, only with -setup ----------

func (s *server) pair(w http.ResponseWriter, r *http.Request) {
	var input struct{ Code string }
	p := s.people[r.PathValue("person")]
	if p == nil {
		problem(w, http.StatusNotFound, "Diese Person gibt es nicht.")
		return
	}
	if !decode(w, r, &input) {
		return
	}
	if !friendCode.MatchString(input.Code) {
		problem(w, http.StatusBadRequest, "Der Code besteht nur aus Ziffern.")
		return
	}
	if !p.acquire(r.Context()) {
		return
	}
	defer p.release()
	if p.paired() {
		problem(w, http.StatusConflict, p.Name+" ist schon verbunden.")
		return
	}
	p.close()
	if err := p.pair(input.Code); err != nil {
		frameProblem(w, p, err, "Das Verbinden hat nicht geklappt. Ist der Code richtig und noch gültig? ("+err.Error()+")")
		return
	}
	respond(w, map[string]bool{"ok": true})
}

func (s *server) unpair(w http.ResponseWriter, r *http.Request) {
	p := s.people[r.PathValue("person")]
	if p == nil {
		problem(w, http.StatusNotFound, "Diese Person gibt es nicht.")
		return
	}
	if !p.acquire(r.Context()) {
		return
	}
	defer p.release()
	p.close()
	if err := mobile.Forget(p.path, p.label()); err != nil {
		frameProblem(w, p, err, "Die Verbindung konnte nicht entfernt werden.")
		return
	}
	respond(w, map[string]bool{"ok": true})
}

// access asks the frame's owner to let the viewer see the photos, or delete them.
func (s *server) access(w http.ResponseWriter, r *http.Request) {
	var input struct{ Manage bool }
	if !decode(w, r, &input) {
		return
	}
	v := s.viewer
	if !v.acquire(r.Context()) {
		return
	}
	defer v.release()
	err := v.connect()
	if err == nil {
		err = v.conn.RequestPhotoAccess(input.Manage)
	}
	v.listed = false
	if err != nil {
		v.close()
		frameProblem(w, v, err, "Keine Zustimmung bekommen. Jemand muss die Anfrage direkt am Bilderrahmen bestätigen. ("+err.Error()+")")
		return
	}
	respond(w, map[string]bool{"ok": true})
}
