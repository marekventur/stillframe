// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/scrypt"
)

// One password for the whole family, then a signed cookie for a year. There is
// no way to run without a password.
const (
	cookieAge = 365 * 24 * time.Hour

	maxFailures   = 10
	failureWindow = 15 * time.Minute
	// Addresses are cheap, so there is also a total. A stranger can use it up
	// and stop new logins for a while; devices that are logged in stay so.
	maxTotalFailures   = 100
	totalFailureWindow = 24 * time.Hour
)

type loginResult int

const (
	loginOK loginResult = iota
	loginWrong
	loginBlocked // This address guessed too often.
	loginClosed  // Everyone together guessed too often.
)

type auth struct {
	salt, digest []byte
	key          []byte
	now          func() time.Time

	mu       sync.Mutex
	failures map[string][]time.Time
	total    []time.Time
}

// Phones like to add a space after a suggested word, so spaces around a password
// never count, neither when it is set nor at login.
const minPassword = 12 // Characters, in the shared password.

func deriveKey(password string, salt []byte) ([]byte, error) {
	return scrypt.Key([]byte(strings.TrimSpace(password)), salt, 1<<14, 8, 1, 64)
}

func hashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	rand.Read(salt)
	digest, err := deriveKey(password, salt)
	return "scrypt:" + hex.EncodeToString(salt) + ":" + hex.EncodeToString(digest), err
}

// newAuth fails on a malformed hash: at login it would look like a wrong
// password for ever.
func newAuth(hash string, secret []byte) (*auth, error) {
	parts := strings.Split(strings.TrimSpace(hash), ":")
	if len(parts) != 3 || parts[0] != "scrypt" {
		return nil, errors.New("the password hash is missing or malformed; make one with -hash-password")
	}
	salt, err1 := hex.DecodeString(parts[1])
	digest, err2 := hex.DecodeString(parts[2])
	if err1 != nil || err2 != nil || len(salt) < 16 || len(digest) != 64 {
		return nil, errors.New("the password hash is malformed; make one with -hash-password")
	}
	if len(secret) < 32 {
		return nil, errors.New("the cookie secret is too short")
	}
	// With the hash in the key, a new password logs every device out.
	mac := hmac.New(sha256.New, secret)
	mac.Write(digest)
	return &auth{salt: salt, digest: digest, key: mac.Sum(nil), now: time.Now, failures: map[string][]time.Time{}}, nil
}

func loadOrCreateSecret(path string) ([]byte, error) {
	secret, err := os.ReadFile(path)
	if !errors.Is(err, os.ErrNotExist) {
		return secret, err
	}
	secret = make([]byte, 32)
	rand.Read(secret)
	return secret, writeFile(path, secret)
}

func (a *auth) sign(expires string) string {
	mac := hmac.New(sha256.New, a.key)
	mac.Write([]byte(expires))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (a *auth) makeCookie() string {
	expires := strconv.FormatInt(a.now().Add(cookieAge).Unix(), 10)
	return expires + "." + a.sign(expires)
}

func (a *auth) cookieValid(value string) bool {
	expires, signature, ok := strings.Cut(value, ".")
	if !ok || !hmac.Equal([]byte(signature), []byte(a.sign(expires))) {
		return false
	}
	at, err := strconv.ParseInt(expires, 10, 64)
	return err == nil && at > a.now().Unix()
}

// guesser is who a failed login counts against. One IPv6 connection owns a
// whole /64, so single addresses would allow endless guessing.
func guesser(address string) string {
	ip, err := netip.ParseAddr(address)
	if err != nil {
		return address
	}
	ip = ip.Unmap().WithZone("")
	if ip.Is4() {
		return ip.String()
	}
	prefix, _ := ip.Prefix(64)
	return prefix.String()
}

func recent(times []time.Time, cutoff time.Time) []time.Time {
	for len(times) > 0 && !times[0].After(cutoff) {
		times = times[1:]
	}
	return times
}

func (a *auth) login(address, password string) loginResult {
	address = guesser(address)
	// One check at a time, so guessing cannot pile up memory or CPU.
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	a.total = recent(a.total, now.Add(-totalFailureWindow))
	if len(a.total) >= maxTotalFailures {
		return loginClosed
	}
	// The total keeps this map small, so old entries only need this tidying.
	for who, times := range a.failures {
		if times = recent(times, now.Add(-failureWindow)); len(times) == 0 {
			delete(a.failures, who)
		} else {
			a.failures[who] = times
		}
	}
	if len(a.failures[address]) >= maxFailures {
		return loginBlocked
	}
	digest, err := deriveKey(password, a.salt)
	if err == nil && hmac.Equal(digest, a.digest) {
		return loginOK
	}
	a.failures[address] = append(a.failures[address], now)
	a.total = append(a.total, now)
	return loginWrong
}
