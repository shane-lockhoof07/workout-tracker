package internal

// Public demo mode (DEMO=true, in-memory data only).
//
// Anyone may sign in as the demo athletes with a published password. What
// would let one visitor lock the others out, reach outside, or change how the
// demo works is refused, and every address gets a request budget. Data is
// generated at start and lost on restart, which is the reset.

import (
	"net/http"
	"strconv"
	"time"

	"workout-tracker/internal/auth"
)

// DemoConfig is set only in demo mode.
type DemoConfig struct {
	Accounts []string // usernames to show on the sign-in page
	Password string   // published: it is the demo's
	All      *auth.Window
	Writes   *auth.Window
}

// NewDemoConfig has the default budgets: 600 requests and 120 changes per
// address per ten minutes.
func NewDemoConfig(accounts []string, password string) *DemoConfig {
	return &DemoConfig{Accounts: accounts, Password: password,
		All:    &auth.Window{Limit: 600, Span: 10 * time.Minute},
		Writes: &auth.Window{Limit: 120, Span: 10 * time.Minute}}
}

// demoBlocked: routes refused in the demo.
var demoBlocked = map[string]bool{
	"POST /api/auth/password":             true,
	"POST /api/auth/logout-everywhere":    true,
	"POST /api/admin/users":               true,
	"PATCH /api/admin/users/{id}":         true,
	"POST /api/admin/users/{id}/password": true,
	"POST /api/admin/update":              true,
	"POST /api/devices":                   true,
	"POST /api/app-tokens":                true,
	"/api/garmin/login":                   true,
	"/api/garmin/logout":                  true,
	"/api/garmin/mfa":                     true,
	"/api/garmin/import":                  true,
	"/api/garmin/backfill":                true,
	"/api/garmin/sync":                    true,
	"POST /api/scheduler/run":             true,
}

const MsgDemo = "Not available in the demo"

// demoCheck applies the demo's rules before the access guard. It returns
// false after answering the request itself.
func (a *API) demoCheck(rt Route, w http.ResponseWriter, r *http.Request) bool {
	d := a.Demo
	if d == nil {
		return true
	}
	if demoBlocked[rt.key()] && !(rt.Method == "" && isRead(r.Method) && rt.Pattern != "/api/garmin/backfill") {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": MsgDemo})
		return false
	}
	ip := auth.ClientIP(r, a.Auth.ForwardedHops)
	limit := func(win *auth.Window) bool {
		if wait := win.RetryAfter(ip); wait > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(wait))
			writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "Slow down a little (demo limit)"})
			return false
		}
		win.Hit(ip)
		return true
	}
	if !isRead(r.Method) && !limit(d.Writes) {
		return false
	}
	return limit(d.All)
}
