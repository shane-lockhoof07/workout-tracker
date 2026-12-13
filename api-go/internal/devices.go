package internal

// Devices and the intake port.
//
// The port also serves the connected apps' feed (feed.go), which has tokens
// of its own: a device token cannot read it, nor an app token log a drink.
//
// The smart coaster posts drinks to /api/intake. That endpoint is served on a
// port of its own (INTAKE_ADDR, :8081 by default) that the ingress never
// routes, so it is not reachable from the internet side of the proxy at all,
// and it authenticates with a per-device token rather than a session. The
// token decides whose drink it is: a device logs for its owner, whatever its
// payload says.

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"workout-tracker/internal/auth"
)

// DeviceTokenPrefix marks a device token, so one pasted in the wrong place
// is recognisable.
const DeviceTokenPrefix = "wtd_"

func (a *API) listDevices(w http.ResponseWriter, r *http.Request) {
	list, err := a.Auth.Store.Devices(r.Context(), userID(r))
	if err != nil {
		log.Printf("devices: list: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (a *API) createDevice(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if !readBody(r, &in) || strings.TrimSpace(in.Name) == "" || len(in.Name) > 64 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Name the device (1-64 characters)"})
		return
	}
	raw, err := auth.NewToken()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
		return
	}
	token := DeviceTokenPrefix + raw
	uid := userID(r)
	id, err := a.Auth.Store.CreateDevice(r.Context(), uid, strings.TrimSpace(in.Name), auth.HashToken(token))
	if err != nil {
		log.Printf("devices: create: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
		return
	}
	a.audit(r, "device.created", "device", strconv.Itoa(id), map[string]any{"user_id": uid, "name": in.Name})
	// The only time the token is shown.
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "name": strings.TrimSpace(in.Name), "token": token})
}

func (a *API) deleteDevice(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	uid := userID(r)
	if err == nil {
		err = a.Auth.Store.DeleteDevice(r.Context(), uid, id)
	}
	if errors.Is(err, ErrNotFound) || (err != nil && id == 0) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "No such device"})
		return
	}
	if err != nil {
		log.Printf("devices: delete: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
		return
	}
	a.audit(r, "device.deleted", "device", strconv.Itoa(id), map[string]any{"user_id": uid})
	w.WriteHeader(http.StatusNoContent)
}

// deviceUser authenticates an intake request by its device token:
// "Authorization: Bearer wtd_..." (or X-Device-Token).
func (a *API) deviceUser(r *http.Request) (uid int, ok bool) {
	tok := strings.TrimSpace(r.Header.Get("X-Device-Token"))
	if h := r.Header.Get("Authorization"); tok == "" && strings.HasPrefix(h, "Bearer ") {
		tok = strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
	}
	if !strings.HasPrefix(tok, DeviceTokenPrefix) || len(tok) > 100 || a.Auth == nil {
		return 0, false
	}
	uid, id, err := a.Auth.Store.DeviceByToken(r.Context(), auth.HashToken(tok))
	if err != nil {
		if !errors.Is(err, ErrNotFound) {
			log.Printf("intake: device lookup: %v", err)
		}
		return 0, false
	}
	a.Auth.Store.TouchDevice(r.Context(), id, time.Now()) //nolint:errcheck
	return uid, true
}

// IntakeHandler serves the intake port: POST /api/intake, GET
// /api/feed/today and nothing else.
func (a *API) IntakeHandler() http.Handler {
	perIP := &auth.Window{Limit: 120, Span: time.Minute}
	mux := http.NewServeMux()
	limited := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			ip := auth.ClientIP(r, 0)
			if wait := perIP.RetryAfter(ip); wait > 0 {
				w.Header().Set("Retry-After", strconv.Itoa(wait))
				writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "slow down"})
				return
			}
			perIP.Hit(ip)
			r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
			h(w, r.WithContext(context.WithValue(r.Context(), ipKey, ip)))
		}
	}
	mux.HandleFunc("POST /api/intake", limited(a.coasterIntake))
	mux.HandleFunc("GET /api/feed/today", limited(a.feedToday))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Not found"})
	})
	return securityHeaders(mux)
}
