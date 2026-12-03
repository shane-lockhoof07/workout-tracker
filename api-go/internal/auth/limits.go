package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// NewToken returns a random session token for the cookie. Only its hash is
// stored, so a database copy cannot be replayed as a session.
func NewToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// HashToken is what the sessions table stores.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// ------------------------------------------------------------- limits --

// Window is an in-memory sliding-window counter per key. In memory is right
// for exactly one replica; it resets on restart, which only loosens a limit.
type Window struct {
	Limit int
	Span  time.Duration
	Now   func() time.Time
	mu    sync.Mutex
	hits  map[string][]time.Time
}

func (w *Window) now() time.Time {
	if w.Now != nil {
		return w.Now()
	}
	return time.Now()
}

func (w *Window) prune(key string, now time.Time) []time.Time {
	hs := w.hits[key]
	i := 0
	for i < len(hs) && now.Sub(hs[i]) > w.Span {
		i++
	}
	hs = hs[i:]
	if len(hs) == 0 {
		delete(w.hits, key)
	} else {
		w.hits[key] = hs
	}
	return hs
}

// RetryAfter is 0 when key is under its limit, else seconds to wait.
func (w *Window) RetryAfter(key string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.hits == nil {
		w.hits = map[string][]time.Time{}
	}
	now := w.now()
	hs := w.prune(key, now)
	if len(hs) < w.Limit {
		return 0
	}
	return int(w.Span-now.Sub(hs[0]))/int(time.Second) + 1
}

// Hit records one event for key.
func (w *Window) Hit(key string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.hits == nil {
		w.hits = map[string][]time.Time{}
	}
	w.hits[key] = append(w.prune(key, w.now()), w.now())
}

// Reset clears key (a successful login clears its username's failures).
func (w *Window) Reset(key string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.hits, key)
}

// ------------------------------------------------------------ client IP --

// ClientIP is the address `hops` trusted proxies back: each proxy appends
// one X-Forwarded-For entry, so the client is that many entries from the
// end. With hops = 0 (or too few entries) it is the TCP peer. A client can
// prepend whatever it likes to the header; it can't change the entries our
// own proxies appended.
func ClientIP(r *http.Request, hops int) string {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		peer = r.RemoteAddr
	}
	if hops <= 0 {
		return peer
	}
	var parts []string
	for _, h := range r.Header.Values("X-Forwarded-For") {
		for _, p := range strings.Split(h, ",") {
			if p = strings.TrimSpace(p); p != "" {
				parts = append(parts, p)
			}
		}
	}
	if len(parts) < hops {
		return peer
	}
	ip := parts[len(parts)-hops]
	if net.ParseIP(ip) == nil {
		return peer
	}
	return ip
}
