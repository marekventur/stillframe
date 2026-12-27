// SPDX-License-Identifier: GPL-3.0-or-later

// Command stillframe-family is a German web page on which one family sends
// photos to one Frameo frame. There is one shared password; after it, everyone
// picks their name from a list, and photos go out through that person's own
// pairing. The names are a convenience, not a protection: whoever has the
// password can pick any of them.
package main

import (
	"bufio"
	"embed"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

//go:embed site
var assets embed.FS

func main() {
	port := flag.Int("port", 8790, "HTTP port on 127.0.0.1")
	socket := flag.String("socket", "", "listen on this unix socket instead of a port")
	pair := flag.String("pair", "", "pair this person, with the friend code read from standard input, and exit")
	host := flag.String("host", "", "the site's public host name")
	config := flag.String("family", "", "JSON file with the people")
	hashFile := flag.String("password-hash", "", "file with the hash of the shared password")
	state := flag.String("state", "", "directory for the pairings and who sent what")
	archiveDir := flag.String("archive", "", "keep a copy of everything on the frame in this directory")
	setup := flag.Bool("setup", false, "offer the page for pairing people with the frame")
	hash := flag.Bool("hash-password", false, "read a password from standard input, print its hash and exit")
	flag.Parse()
	if *hash {
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		password := strings.TrimSpace(line)
		if len(password) < minPassword {
			log.Fatalf("use at least %d characters", minPassword)
		}
		out, err := hashPassword(password)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(out)
		return
	}
	s, err := newServer(*host, *config, *hashFile, *state, *setup)
	if err != nil {
		log.Fatal(err)
	}
	if *pair != "" {
		if err := s.pairFromInput(*pair, os.Stdin); err != nil {
			log.Fatal(err)
		}
		fmt.Println("paired", *pair)
		return
	}
	listener, err := listen(*socket, *port)
	if err != nil {
		log.Fatal(err)
	}
	if *archiveDir != "" {
		a, err := s.newArchive(*archiveDir)
		if err != nil {
			log.Fatal(err)
		}
		s.archive = a
		go a.run(s.viewer.paired)
	}
	log.Printf("serving %s on %s, setup page: %v", *host, listener.Addr(), *setup)
	log.Fatal((&http.Server{
		Handler: s.handler(), ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 2 * time.Minute, IdleTimeout: time.Minute, MaxHeaderBytes: 16 << 10,
	}).Serve(listener))
}

func listen(socket string, port int) (net.Listener, error) {
	if socket == "" {
		return net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	}
	if err := os.Remove(socket); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		return nil, err
	}
	// Any local user may connect, as with a port; the login is the lock.
	return listener, os.Chmod(socket, 0o666)
}

// pairFromInput works while the server is running: it notices the new file.
func (s *server) pairFromInput(id string, input io.Reader) error {
	p := s.people[id]
	if p == nil {
		return fmt.Errorf("there is no person with the id %q", id)
	}
	if p.paired() {
		return fmt.Errorf("%s is already paired", id)
	}
	line, _ := bufio.NewReader(input).ReadString('\n')
	code := strings.NewReplacer(" ", "", "-", "", "\n", "", "\r", "").Replace(line)
	if !friendCode.MatchString(code) {
		return fmt.Errorf("that is not a friend code")
	}
	return p.pair(code)
}

func newServer(host, config, hashFile, state string, setup bool) (*server, error) {
	if host == "" || config == "" || hashFile == "" || state == "" {
		return nil, fmt.Errorf("-host, -family, -password-hash and -state are all required")
	}
	f, err := loadFamily(config)
	if err != nil {
		return nil, err
	}
	hash, err := os.ReadFile(hashFile)
	if err != nil {
		return nil, err
	}
	pairings := filepath.Join(state, "pairings")
	if err := os.MkdirAll(pairings, 0o700); err != nil {
		return nil, err
	}
	secret, err := loadOrCreateSecret(filepath.Join(state, "cookie-secret"))
	if err != nil {
		return nil, err
	}
	a, err := newAuth(string(hash), secret)
	if err != nil {
		return nil, err
	}
	sent, err := loadSent(filepath.Join(state, "sent.json"))
	if err != nil {
		return nil, err
	}
	s := &server{
		host: host, auth: a, sent: sent, setup: setup, people: map[string]*person{},
		uploads: make(chan struct{}, 4), previews: newPreviews(64 << 20), previewLane: make(chan struct{}, 1),
	}
	for _, m := range f.People {
		p := &person{member: m, path: filepath.Join(pairings, m.ID+".json"), gate: make(chan struct{}, 1)}
		s.people[m.ID] = p
		s.order = append(s.order, p)
	}
	s.viewer = s.people[f.Viewer]
	s.site, err = fs.Sub(assets, "site")
	return s, err
}

// Reachable without the password: what the login page needs, and the icons,
// which phones fetch without cookies. Everything else needs the cookie, so a
// new route is closed until it is added here.
func public(p string) bool {
	switch p {
	case "/login", "/login.js", "/robots.txt", "/style.css", "/manifest.webmanifest":
		return true
	}
	return path.Dir(p) == "/icons" && path.Clean(p) == p
}

const (
	pagePolicy = "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' blob:; " +
		"manifest-src 'self'; worker-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'"
	// A worker follows the policy it was served with. Only this one may run
	// WebAssembly, and it can load nothing but its decoder.
	workerPolicy = "default-src 'none'; script-src 'self' 'wasm-unsafe-eval'; connect-src 'self'; " +
		"form-action 'none'; frame-ancestors 'none'; base-uri 'none'"
)

func (s *server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /login", func(w http.ResponseWriter, r *http.Request) { s.loginPage(w, http.StatusOK, "") })
	mux.HandleFunc("POST /login", s.login)
	mux.HandleFunc("POST /logout", s.logout)
	mux.HandleFunc("GET /robots.txt", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "User-agent: *\nDisallow: /\n") })
	mux.HandleFunc("GET /api/status", s.status)
	mux.HandleFunc("PUT /api/person", s.choose)
	mux.HandleFunc("POST /api/photos", s.send)
	mux.HandleFunc("GET /api/photos", s.photos)
	mux.HandleFunc("GET /api/photos/{id}", s.photo)
	mux.HandleFunc("DELETE /api/photos/{id}", s.deletePhoto)
	if s.setup {
		mux.HandleFunc("GET /einrichten", func(w http.ResponseWriter, r *http.Request) {
			http.ServeFileFS(w, r, s.site, "einrichten.html")
		})
		mux.HandleFunc("POST /api/pairings/{person}", s.pair)
		mux.HandleFunc("DELETE /api/pairings/{person}", s.unpair)
		mux.HandleFunc("POST /api/access", s.access)
	}
	files := http.FileServerFS(s.site)
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if !s.setup && strings.HasPrefix(r.URL.Path, "/einrichten") {
			http.NotFound(w, r)
			return
		}
		files.ServeHTTP(w, r)
	})

	origin := http.NewCrossOriginProtection()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", pagePolicy)
		if r.URL.Path == "/heic-worker.js" {
			h.Set("Content-Security-Policy", workerPolicy)
		}
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Robots-Tag", "noindex, nofollow")
		h.Set("Cache-Control", "no-cache")
		api := strings.HasPrefix(r.URL.Path, "/api/")
		if api {
			h.Set("Cache-Control", "no-store")
		}
		if r.Host != s.host {
			http.Error(w, "unknown host", http.StatusMisdirectedRequest)
			return
		}
		if origin.Check(r) != nil {
			problem(w, http.StatusForbidden, "Bitte lade die Seite neu und versuche es noch einmal.")
			return
		}
		if !public(r.URL.Path) && !s.loggedIn(r) {
			if api {
				problem(w, http.StatusUnauthorized, "Bitte melde dich neu an.")
			} else {
				http.Redirect(w, r, "/login", http.StatusSeeOther)
			}
			return
		}
		if !public(r.URL.Path) {
			s.lastUse.Store(time.Now().UnixNano())
		}
		mux.ServeHTTP(w, r)
	})
}
