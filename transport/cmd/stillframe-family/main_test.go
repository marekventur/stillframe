// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/borje/unframeo/internal/config"
	"github.com/borje/unframeo/internal/sdg"
)

const testPassword = "ein gutes passwort"

func testServer(t *testing.T, setup bool) *server {
	t.Helper()
	dir := t.TempDir()
	hash, err := hashPassword(testPassword + " ")
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "hash"), []byte(hash+"\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "family.json"), []byte(`{"viewer":"a","people":[{"id":"a","name":"Anna"},{"id":"b","name":"Bernd"}]}`), 0o600)
	s, err := newServer("frame.test", filepath.Join(dir, "family.json"), filepath.Join(dir, "hash"), filepath.Join(dir, "state"), setup)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

type call struct {
	method, path, body, person, host, site string
	loggedOut                              bool
}

func (s *server) do(c call) *httptest.ResponseRecorder {
	r := httptest.NewRequest(c.method, "http://frame.test"+c.path, strings.NewReader(c.body))
	r.Host = "frame.test"
	if c.host != "" {
		r.Host = c.host
	}
	if c.site != "" {
		r.Header.Set("Sec-Fetch-Site", c.site)
	}
	if !c.loggedOut {
		r.AddCookie(&http.Cookie{Name: loginCookie, Value: s.auth.makeCookie()})
	}
	if c.person != "" {
		r.AddCookie(&http.Cookie{Name: personCookie, Value: c.person})
	}
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, r)
	return w
}

func TestEverythingButTheLoginNeedsThePassword(t *testing.T) {
	s := testServer(t, true)
	for path, want := range map[string]int{
		"/login": 200, "/login.js": 200, "/style.css": 200, "/manifest.webmanifest": 200, "/icons/icon-192.png": 200, "/robots.txt": 200,
		"/": 303, "/app.js": 303, "/index.html": 303, "/einrichten": 303, "/heic-worker.js": 303, "/icons/../app.js": 303, "/icons": 303, "/nothing": 303,
		"/api/status": 401, "/api/photos": 401, "/api/photos/1": 401, "/api/photos/1?klein": 401,
	} {
		if got := s.do(call{method: "GET", path: path, loggedOut: true}).Code; got != want {
			t.Errorf("GET %s without login: %d, want %d", path, got, want)
		}
	}
	for _, c := range []call{
		{method: "POST", path: "/api/photos"}, {method: "PUT", path: "/api/person"}, {method: "DELETE", path: "/api/photos/1"},
		{method: "POST", path: "/api/pairings/a"}, {method: "DELETE", path: "/api/pairings/a"}, {method: "POST", path: "/api/access"},
	} {
		c.loggedOut = true
		if got := s.do(c).Code; got != 401 {
			t.Errorf("%s %s without login: %d", c.method, c.path, got)
		}
	}
}

func TestLogin(t *testing.T) {
	s := testServer(t, false)
	try := func(password string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "http://frame.test/login", strings.NewReader(url.Values{"password": {password}}.Encode()))
		r.Host = "frame.test"
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("X-Forwarded-For", "1.2.3.4, 203.0.113.9")
		w := httptest.NewRecorder()
		s.handler().ServeHTTP(w, r)
		return w
	}
	w := try(testPassword + " ") // Phones add a space after a suggested word.
	if w.Code != 303 {
		t.Fatalf("right password: %d", w.Code)
	}
	c := w.Result().Cookies()[0]
	if !s.auth.cookieValid(c.Value) || !c.Secure || !c.HttpOnly || c.MaxAge != 31536000 {
		t.Errorf("cookie: %+v", c)
	}
	for range maxTotalFailures + 1 { // Junk is not a guess.
		if got := try(" ").Code; got != 400 {
			t.Fatalf("empty password: %d", got)
		}
		if got := try("admin123").Code; got != 401 {
			t.Fatalf("short password: %d", got)
		}
	}
	for range maxFailures {
		if got := try("ein falsches Passwort").Code; got != 401 {
			t.Fatalf("wrong password: %d", got)
		}
	}
	if got := try(testPassword).Code; got != 429 {
		t.Errorf("after %d failures: %d", maxFailures, got)
	}
	if len(s.auth.failures["203.0.113.9"]) != maxFailures {
		t.Errorf("failures were not counted against the address Caddy saw: %v", s.auth.failures)
	}
}

func TestLoginLimits(t *testing.T) {
	a := testServer(t, false).auth
	now := time.Now()
	a.now = func() time.Time { return now }
	for range maxFailures {
		a.login("2001:db8::1", "x")
	}
	if a.login("2001:db8::ffff", testPassword) != loginBlocked {
		t.Error("the same IPv6 network got more guesses")
	}
	if a.login("2001:db8:1::1", testPassword) != loginOK {
		t.Error("another network was blocked")
	}
	now = now.Add(failureWindow + time.Second)
	if a.login("2001:db8::1", testPassword) != loginOK {
		t.Error("still blocked after the window")
	}
	for i := range maxTotalFailures - maxFailures {
		a.login(fmt.Sprintf("10.0.0.%d", i), "x")
	}
	if a.login("10.9.9.9", testPassword) != loginClosed {
		t.Error("the total limit did not close the login")
	}
	now = now.Add(totalFailureWindow + time.Second)
	if a.login("10.9.9.9", testPassword) != loginOK {
		t.Error("still closed a day later")
	}
}

func TestCookies(t *testing.T) {
	s := testServer(t, false)
	good := s.auth.makeCookie()
	expires, signature, _ := strings.Cut(good, ".")
	for _, bad := range []string{"", ".", expires, "9" + good, expires + ".x" + signature, "99999999999." + signature} {
		if s.auth.cookieValid(bad) {
			t.Errorf("accepted %q", bad)
		}
	}
	later := time.Now().Add(cookieAge + time.Minute)
	s.auth.now = func() time.Time { return later }
	if s.auth.cookieValid(good) {
		t.Error("accepted an expired cookie")
	}
	// Same secret, new password: old cookies must stop working.
	hash, _ := hashPassword("ein anderes passwort")
	secret, _ := os.ReadFile(filepath.Join(filepath.Dir(s.sent.path), "cookie-secret"))
	other, err := newAuth(hash, secret)
	if err != nil || other.cookieValid(good) {
		t.Error("a new password did not log devices out", err)
	}
}

func TestBadConfiguration(t *testing.T) {
	for _, hash := range []string{"", "passwort", "scrypt:00:00", "scrypt::"} {
		if _, err := newAuth(hash, make([]byte, 32)); err == nil {
			t.Errorf("accepted the hash %q", hash)
		}
	}
	file := filepath.Join(t.TempDir(), "f.json")
	for _, people := range []string{
		`{}`, `{"viewer":"c","people":[{"id":"a","name":"A"}]}`, `{"viewer":"../x","people":[{"id":"../x","name":"A"}]}`,
		`{"viewer":"a","people":[{"id":"a","name":" "}]}`, `{"viewer":"a","people":[{"id":"a","name":"A"},{"id":"a","name":"B"}]}`,
	} {
		os.WriteFile(file, []byte(people), 0o600)
		if _, err := loadFamily(file); err == nil {
			t.Errorf("accepted %s", people)
		}
	}
}

func TestDeletingNeedsTheSender(t *testing.T) {
	s := testServer(t, false)
	s.sent.add(5, sentPhoto{By: "b"})
	for _, c := range []call{
		{path: "/api/photos/5"}, {path: "/api/photos/5", person: "a"}, {path: "/api/photos/6", person: "a"},
		{path: "/api/photos/6"}, {path: "/api/photos/5", person: "nobody"},
	} {
		c.method = "DELETE"
		if got := s.do(c).Code; got != 403 {
			t.Errorf("%s as %q: %d, want 403", c.path, c.person, got)
		}
	}
	// The sender gets as far as the frame, which is not paired here.
	if got := s.do(call{method: "DELETE", path: "/api/photos/5", person: "b"}).Code; got != 502 {
		t.Errorf("as the sender: %d, want 502", got)
	}
	again, err := loadSent(s.sent.path)
	if err != nil || again.get(5).By != "b" {
		t.Error("the sender was not kept", err)
	}
}

func TestSetupIsOnlyThereWhenAskedFor(t *testing.T) {
	calls := []call{
		{method: "GET", path: "/einrichten"}, {method: "GET", path: "/einrichten.html"}, {method: "GET", path: "/einrichten.js"}, {method: "POST", path: "/api/pairings/a", body: `{"code":"x"}`},
		{method: "DELETE", path: "/api/pairings/x"}, {method: "POST", path: "/api/access", body: "x"},
	}
	off, on := testServer(t, false), testServer(t, true)
	for _, c := range calls {
		if got := off.do(c).Code; got != 404 && got != 405 {
			t.Errorf("%s %s without -setup: %d", c.method, c.path, got)
		}
		if got := on.do(c).Code; got != 200 && got != 400 && c.path != "/api/pairings/x" {
			t.Errorf("%s %s with -setup: %d", c.method, c.path, got)
		}
	}
}

func TestOtherSitesCannotUseTheLogin(t *testing.T) {
	s := testServer(t, true)
	if got := s.do(call{method: "PUT", path: "/api/person", body: `{"id":"a"}`, site: "cross-site"}).Code; got != 403 {
		t.Errorf("request from another site: %d", got)
	}
	if got := s.do(call{method: "GET", path: "/", host: "evil.test"}).Code; got != 421 {
		t.Errorf("another host name: %d", got)
	}
	if got := s.do(call{method: "PUT", path: "/api/person", body: `{"id":"a"}`, site: "same-origin"}).Code; got != 200 {
		t.Errorf("own page: %d", got)
	}
}

func TestPreviewsStayWithinTheirLimit(t *testing.T) {
	p := newPreviews(80)
	for id := range int64(20) {
		p.put(id, make([]byte, 10))
	}
	p.drop(19)
	p.put(100, make([]byte, 11))
	if p.size != 70 || len(p.data) != 7 || len(p.order) != 7 || p.get(0) != nil || p.get(18) == nil {
		t.Errorf("size %d, %d photos, order %v", p.size, len(p.data), p.order)
	}
}

func TestPairingFromAnotherStillframe(t *testing.T) {
	s := testServer(t, false)
	if err := s.pairFromInput("nobody", strings.NewReader("1234567\n")); err == nil {
		t.Error("paired somebody who does not exist")
	}
	if err := s.pairFromInput("b", strings.NewReader("code\n")); err == nil || s.people["b"].paired() {
		t.Error("accepted a bad code")
	}
	cfg, _, err := config.Create(s.viewer.path)
	if err != nil {
		t.Fatal(err)
	}
	if s.viewer.paired() {
		t.Error("paired without a frame")
	}
	if _, err := cfg.AddFrame("Another name", sdg.PeerID{1}); err != nil {
		t.Fatal(err)
	}
	if got := s.viewer.label(); got != "Another name" {
		t.Errorf("label %q", got)
	}
	if err := s.pairFromInput("a", strings.NewReader("1234567\n")); err == nil {
		t.Error("paired somebody twice")
	}
}

func TestUnixSocket(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.sock")
	for range 2 { // The second time, the old socket file is in the way.
		l, err := listen(path, 0)
		if err != nil {
			t.Fatal(err)
		}
		l.(*net.UnixListener).SetUnlinkOnClose(false)
		l.Close()
	}
}
