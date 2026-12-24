package internal

import (
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Notifications on the phone, by Web Push. A browser that agrees gives an
// address at its maker's push service. A message there is empty, only signed
// with the server's key (VAPID, RFC 8292), and public/sw.js asks the API what to
// show: so no push service sees anything of the athlete's. service-garmin makes
// the request (app/web_push.py), since the API cannot reach the internet.

// PushSubscription is a browser to notify, and the last week it was told about.
type PushSubscription struct{ Endpoint, ReportedWeek string }

type PushStore interface {
	PushSubscriptions(uid int) ([]PushSubscription, error)
	// SavePushSubscription takes the browser over from anyone else.
	SavePushSubscription(uid int, endpoint, zone string) error
	DeletePushSubscription(uid int, endpoint string) error
	MarkReported(uid int, endpoint, week string) error
	// PushKey is the server's signing key: fresh, if there was none yet.
	PushKey(fresh string) (string, error)
}

// pushHosts are the push services browsers use: Chrome (and most others),
// Firefox, Safari and Edge. The address comes from a request and this server
// then calls it, so nothing else is accepted. A leading dot takes subdomains.
var pushHosts = []string{"fcm.googleapis.com", ".push.services.mozilla.com", ".push.apple.com", ".notify.windows.com"}

func pushService(endpoint string) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil || len(endpoint) > 2000 {
		return "", errors.New("endpoint: not a push service address")
	}
	for _, h := range pushHosts {
		if u.Host == h || h[0] == '.' && strings.HasSuffix(u.Host, h) {
			return u.Host, nil
		}
	}
	return "", fmt.Errorf("endpoint: this browser's push service (%s) is not one the app can send to", u.Host)
}

var b64 = base64.RawURLEncoding

// pushKey is the server's signing key, made the first time it is needed, with
// its public half as browsers want it.
func (a *API) pushKey() (*ecdsa.PrivateKey, string, error) {
	fresh, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, "", err
	}
	kept, err := a.Push.PushKey(b64.EncodeToString(fresh.Bytes()))
	raw, err2 := b64.DecodeString(kept)
	key, err3 := ecdsa.ParseRawPrivateKey(elliptic.P256(), raw)
	if err := errors.Join(err, err2, err3); err != nil {
		return nil, "", err
	}
	pub, err := key.PublicKey.Bytes()
	return key, b64.EncodeToString(pub), err
}

// vapidHeader proves to a push service that a message is from the server the
// browser agreed to.
func vapidHeader(key *ecdsa.PrivateKey, pub, host string) (string, error) {
	token := b64.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`)) + "." + b64.EncodeToString(fmt.Appendf(nil,
		`{"aud":"https://%s","exp":%d,"sub":"https://github.com/shane-lockhoof07/workout-tracker"}`,
		host, time.Now().Add(12*time.Hour).Unix()))
	sum := sha256.Sum256([]byte(token))
	r, s, err := ecdsa.Sign(rand.Reader, key, sum[:])
	if err != nil {
		return "", err
	}
	sig := append(r.FillBytes(make([]byte, 32)), s.FillBytes(make([]byte, 32))...)
	return "vapid t=" + token + "." + b64.EncodeToString(sig) + ", k=" + pub, nil
}

// errPushGone is a browser that was turned off or reset. Nobody has to act on it.
var errPushGone = errors.New("this browser no longer takes notifications")

// push wakes one browser, and forgets one that is gone.
func (a *API) push(uid int, endpoint string) error {
	host, err := pushService(endpoint)
	if err != nil {
		return err
	}
	key, pub, err := a.pushKey()
	if err != nil {
		return err
	}
	signed, err := vapidHeader(key, pub, host)
	if err != nil {
		return err
	}
	var out struct{ Status int }
	err = a.Garmin.service("POST", "push/send", uid, nil, map[string]any{"endpoint": endpoint,
		// TTL: a phone that is off gets it for a day.
		"headers": map[string]string{"Authorization": signed, "TTL": "86400"}}, &out)
	switch {
	case err != nil:
		return err
	case out.Status == http.StatusNotFound || out.Status == http.StatusGone:
		if err := a.Push.DeletePushSubscription(uid, endpoint); err != nil {
			return err
		}
		return errPushGone
	case out.Status < 200 || out.Status > 299:
		return fmt.Errorf("the push service answered %d", out.Status)
	}
	return nil
}

func (a *API) canPush() bool { return a.Garmin != nil && a.Push != nil }

// pushStatus gives a browser the key to subscribe with, and the addresses that
// are the caller's: a browser can hold one that was someone else's.
func (a *API) pushStatus(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"available": a.canPush()}
	if a.canPush() {
		_, pub, err := a.pushKey()
		subs, err2 := a.Push.PushSubscriptions(userID(r))
		if err = errors.Join(err, err2); err != nil {
			log.Printf("push: %v", err)
		}
		mine := []string{}
		for _, s := range subs {
			mine = append(mine, s.Endpoint)
		}
		out["available"], out["public_key"], out["endpoints"] = err == nil, pub, mine
	}
	writeJSON(w, http.StatusOK, out)
}

// pushSubscribe adds a browser once its push service took a first message, so
// that whether it works is known now rather than on Sunday.
func (a *API) pushSubscribe(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Endpoint string `json:"endpoint"`
		Timezone string `json:"timezone"`
	}
	if !readBody(r, &in) || !a.canPush() {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Notifications are not set up on the server"})
		return
	}
	uid := userID(r)
	// Nine o'clock is the athlete's, and only their browser knows where they
	// are. A zone this build has not heard of leaves the one they had.
	if _, err := time.LoadLocation(in.Timezone); err != nil || in.Timezone == "" {
		in.Timezone = userZone(a.userByID(uid)).String()
	}
	err := a.push(uid, in.Endpoint)
	if err == nil {
		err = a.Push.SavePushSubscription(uid, in.Endpoint, in.Timezone)
	}
	a.audit(r, "push.subscribe", "user", strconv.Itoa(uid), map[string]any{"ok": err == nil})
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "Could not turn notifications on: " + err.Error()})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
