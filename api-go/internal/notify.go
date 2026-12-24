package internal

import (
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"workout-tracker/internal/crypto"
)

// Notifications on the phone, through ntfy (https://ntfy.sh), as the other apps
// here send theirs. Whoever knows a topic's name can read it and post to it, so
// names are long and random, stored sealed and shown once, and a message never
// says anything about the athlete. service-garmin makes the request
// (app/notify.py), since the API cannot reach the internet.

// NotifyTopic is where one athlete's notifications go.
type NotifyTopic struct {
	Sealed string
	// Link is what tapping one opens.
	Link string
	// ReportedWeek is the last week whose report it was sent.
	ReportedWeek string
}

type NotifyStore interface {
	// NotifyTopic is nil when notifications are off.
	NotifyTopic(uid int) (*NotifyTopic, error)
	// SaveNotifyTopic replaces any earlier one, and sets the time zone.
	SaveNotifyTopic(uid int, sealed, link, zone string) error
	DeleteNotifyTopic(uid int) error
	MarkReported(uid int, week string) error
}

type Notifier struct {
	Store NotifyStore
	Keys  *crypto.Keyring
	// Server is the ntfy server. Only the deployment can set it.
	Server string
}

// NotifyContext binds a sealed topic to its owner.
func NotifyContext(uid int) string { return fmt.Sprintf("user:%d:ntfy_topic", uid) }

// newTopic is "wkt-" and 26 characters of a-z2-7 (130 bits): easy enough to type
// on a phone, impossible to guess.
func newTopic() string {
	const abc = "abcdefghijklmnopqrstuvwxyz234567"
	b := make([]byte, 26)
	rand.Read(b) // never fails
	for i := range b {
		b[i] = abc[b[i]%32]
	}
	return "wkt-" + string(b)
}

func (a *API) canNotify() bool {
	return a.Garmin != nil && a.Notify != nil && a.Notify.Keys.Configured()
}

// notify sends one message to an athlete's topic.
func (a *API) notify(uid int, t *NotifyTopic, message string) error {
	topic, err := a.Notify.Keys.Open(NotifyContext(uid), t.Sealed)
	if err != nil {
		return fmt.Errorf("the topic cannot be read: %w", err)
	}
	var out struct{ Status int }
	err = a.Garmin.service("POST", "notify/send", uid, nil, map[string]string{"server": a.Notify.Server,
		"topic": topic, "title": "Workout Tracker", "message": message, "click": t.Link}, &out)
	if err == nil && (out.Status < 200 || out.Status > 299) {
		err = fmt.Errorf("ntfy answered %d", out.Status)
	}
	return err
}

func (a *API) notifyStatus(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"available": a.canNotify(), "on": false}
	if a.canNotify() {
		t, err := a.Notify.Store.NotifyTopic(userID(r))
		if err != nil {
			log.Printf("notify: %v", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
			return
		}
		out["on"] = t != nil
	}
	writeJSON(w, http.StatusOK, out)
}

// notifyCreate makes a new topic and returns its name, this once.
func (a *API) notifyCreate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Timezone string `json:"timezone"`
		Link     string `json:"link"`
	}
	if !readBody(r, &in) || !a.canNotify() {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Notifications are not set up on the server"})
		return
	}
	uid := userID(r)
	// Nine o'clock is the athlete's, and only their browser knows where they
	// are. A zone this build has not heard of leaves the one they had.
	if _, err := time.LoadLocation(in.Timezone); err != nil || in.Timezone == "" {
		in.Timezone = userZone(a.userByID(uid)).String()
	}
	// Only the browser knows the app's address, too. Without a usable one the
	// notification still arrives; tapping it opens nothing.
	if u, err := url.Parse(in.Link); err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" ||
		u.User != nil || len(in.Link) > 500 {
		in.Link = ""
	}
	topic := newTopic()
	sealed, err := a.Notify.Keys.Seal(NotifyContext(uid), topic)
	if err == nil {
		err = a.Notify.Store.SaveNotifyTopic(uid, sealed, in.Link, in.Timezone)
	}
	a.audit(r, "notify.on", "user", strconv.Itoa(uid), map[string]any{"ok": err == nil})
	if err != nil {
		log.Printf("notify: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Could not turn notifications on"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"topic": topic, "server": a.Notify.Server})
}

// notifyTest sends one now, so that whether it works is known before Sunday.
func (a *API) notifyTest(w http.ResponseWriter, r *http.Request) {
	err := errors.New("notifications are off")
	if a.canNotify() {
		var t *NotifyTopic
		if t, err = a.Notify.Store.NotifyTopic(userID(r)); err == nil && t == nil {
			err = errors.New("notifications are off")
		} else if err == nil {
			err = a.notify(userID(r), t, "This is a test. Your weekly report is announced here on Sundays.")
		}
	}
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "Could not send a test: " + err.Error()})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) notifyOff(w http.ResponseWriter, r *http.Request) {
	uid := userID(r)
	if a.Notify != nil {
		err := a.Notify.Store.DeleteNotifyTopic(uid)
		a.audit(r, "notify.off", "user", strconv.Itoa(uid), map[string]any{"ok": err == nil})
		if err != nil {
			log.Printf("notify: %v", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Could not turn notifications off"})
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}
