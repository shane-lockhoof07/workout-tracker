package internal

import (
	"net/http"
	"strconv"
	"sync"
	"time"

	"workout-tracker/internal/auth"
)

// Garmin login and MFA attempts per account. Garmin locks an account (and
// its edge blocks an address) after a burst of failed sign-ins, which would
// take the nightly sync down with it, so a few tries an hour is plenty.
var (
	garminAttemptsOnce sync.Once
	garminAttempts     *auth.Window
)

func (a *API) garminAttempt(w http.ResponseWriter, uid int) bool {
	garminAttemptsOnce.Do(func() { garminAttempts = &auth.Window{Limit: 6, Span: time.Hour} })
	key := strconv.Itoa(uid)
	if wait := garminAttempts.RetryAfter(key); wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(wait))
		writeJSON(w, http.StatusTooManyRequests, map[string]string{
			"error": "Too many Garmin sign-in attempts; wait a while so Garmin does not lock the account"})
		return false
	}
	garminAttempts.Hit(key)
	return true
}
