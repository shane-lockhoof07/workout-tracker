package internal

// Sign-in and access control.
//
// Every route is declared in routeTable with a Policy, and one wrapper
// (guard) enforces it: handlers never decide who may call them. The access
// matrix test walks the same table, so a route without a policy cannot be
// registered at all.
//
// The household model (decided with the users): everyone signed in can read
// everyone's training data, because the app is built around two people who
// plan together. Writes are to your own data only, unless you are an admin.
// Connecting or disconnecting a Garmin, Withings or Google account is always your own: no one,
// admin included, can attach someone else's watch.
//
// Which user's data a request is about is the ?user=N parameter, as before
// sign-in existed; it now defaults to the caller and is checked here. Handlers
// read it through userID(r), which only the guard can set.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"workout-tracker/internal/auth"
)

// Policy says who may call a route.
type Policy int

const (
	// Public: anyone. Sign-in and the health probe.
	Public Policy = iota + 1
	// AnyUser: any signed-in user, about themselves.
	AnyUser
	// Data: GET reads any user's data (the household sees all); any other
	// method writes, and needs the target to be the caller or the caller to
	// be an admin.
	Data
	// Self: the target must be the caller, whatever their role.
	Self
	// Admin: administrators only.
	Admin
	// Private: only the target, unless they share their food diary; then
	// everyone signed in may read it, and still only they may write.
	Private
)

func (p Policy) String() string {
	return [...]string{"", "public", "user", "data", "self", "admin", "private"}[p]
}

// CSRFHeader must accompany every state-changing request. A cross-site form
// cannot set it, and a cross-site fetch that does needs a CORS preflight,
// which this API never grants.
const CSRFHeader, CSRFValue = "X-Requested-With", "workout-tracker"

// maxBody bounds a JSON request. File imports have their own limit.
const maxBody = 1 << 20

// MaxImportBytes bounds a Garmin export upload (service-garmin enforces the
// same).
const MaxImportBytes = 200 << 20

// AuthConfig holds the sign-in settings.
type AuthConfig struct {
	Store       AuthStore
	CookieName  string
	CookiePath  string // the app's base path, so the cookie never reaches other apps on the host
	Secure      bool   // the cookie's Secure flag; false only for plain-http local use
	IdleTTL     time.Duration
	AbsoluteTTL time.Duration
	// ForwardedHops: trusted proxies in front of the API (see auth.ClientIP).
	ForwardedHops int
	LoginByIP     *auth.Window // all attempts per client address
	LoginByUser   *auth.Window // failed attempts per username
	DrinksByIP    *auth.Window // drinks posted from a phone, per client address
	Now           func() time.Time
}

// DefaultAuthConfig is the deployed configuration apart from the store.
func DefaultAuthConfig(store AuthStore) *AuthConfig {
	return &AuthConfig{
		Store: store, CookieName: "wt_session", CookiePath: "/workouts/", Secure: true,
		IdleTTL: 30 * 24 * time.Hour, AbsoluteTTL: 90 * 24 * time.Hour,
		ForwardedHops: 2,
		LoginByIP:     &auth.Window{Limit: 20, Span: 15 * time.Minute},
		LoginByUser:   &auth.Window{Limit: 5, Span: 15 * time.Minute},
		DrinksByIP:    &auth.Window{Limit: 60, Span: time.Minute},
	}
}

func (c *AuthConfig) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Route is one entry of the API. Method "" accepts every method and leaves
// the choice to the handler (the routes that predate sign-in work that way);
// the Data policy then reads GET as a read and anything else as a write.
type Route struct {
	Method, Pattern string
	Policy          Policy
	h               http.HandlerFunc
}

func (rt Route) key() string {
	if rt.Method == "" {
		return rt.Pattern
	}
	return rt.Method + " " + rt.Pattern
}

func (a *API) routeTable() []Route {
	return []Route{
		{"GET", "/api/health", Public, a.health},
		{"POST", "/api/auth/login", Public, a.login},
		// Public to the guard only: it checks a device token (drinks.go).
		{"POST", "/api/drinks", Public, a.phoneDrinks},
		{"POST", "/api/auth/logout", AnyUser, a.logout},
		{"GET", "/api/auth/me", AnyUser, a.me},
		{"POST", "/api/auth/password", AnyUser, a.changePassword},
		{"POST", "/api/auth/logout-everywhere", AnyUser, a.logoutEverywhere},

		{"GET", "/api/admin/users", Admin, a.adminListUsers},
		{"POST", "/api/admin/users", Admin, a.adminCreateUser},
		{"PATCH", "/api/admin/users/{id}", Admin, a.adminUpdateUser},
		{"POST", "/api/admin/users/{id}/password", Admin, a.adminResetPassword},
		{"GET", "/api/admin/audit", Admin, a.adminAudit},
		{"GET", "/api/admin/update", Admin, a.updateStatus},
		{"POST", "/api/admin/update", Admin, a.updateStart},

		{"GET", "/api/admin/ai", Admin, a.aiSettings},
		{"POST", "/api/admin/ai/providers", Admin, a.aiCreateProvider},
		{"PATCH", "/api/admin/ai/providers/{id}", Admin, a.aiUpdateProvider},
		{"DELETE", "/api/admin/ai/providers/{id}", Admin, a.aiDeleteProvider},
		{"POST", "/api/admin/ai/providers/{id}/test", Admin, a.aiTestProvider},
		{"PUT", "/api/admin/ai/routes/{route}", Admin, a.aiSaveRoute},
		{"GET", "/api/admin/ai/calls", Admin, a.listCalls},
		{"GET", "/api/admin/ai/calls/{id}", Admin, a.getCall},
		{"PUT", "/api/admin/ai/calls/{id}/pin", Admin, a.pinCall},
		{"PUT", "/api/admin/ai/limits/default", Admin, a.aiSetDefaultLimit},
		{"PUT", "/api/admin/ai/limits/users/{id}", Admin, a.aiSetUserLimit},

		{"GET", "/api/admin/library", Admin, a.libraryList},
		{"POST", "/api/admin/library", Admin, a.libraryCreate},
		{"PATCH", "/api/admin/library/{id}", Admin, a.libraryUpdate},
		{"DELETE", "/api/admin/library/{id}", Admin, a.libraryDelete},
		{"GET", "/api/ai/usage", Data, a.aiUsage},

		{"GET", "/api/devices", Data, a.listDevices},
		{"POST", "/api/devices", Data, a.createDevice},
		{"DELETE", "/api/devices/{id}", Data, a.deleteDevice},

		// Self, unlike devices: handing out access to your plan is your own
		// decision, not an administrator's.
		{"GET", "/api/app-tokens", Self, a.listAppTokens},
		{"POST", "/api/app-tokens", Self, a.createAppToken},
		{"DELETE", "/api/app-tokens/{id}", Self, a.deleteAppToken},

		{"GET", "/api/users", AnyUser, a.users},
		{"", "/api/dashboard", Data, a.readOnce((*API).dashboard)},
		{"", "/api/activities", Data, a.activities},
		{"GET", "/api/activities/laps", Data, a.activityLaps},
		{"PUT", "/api/activities/{id}/power", Data, a.setRidePower},
		{"GET", "/api/bike-setup", Data, a.bikeSetup},
		{"PUT", "/api/bike-setup", Data, a.bikeSetup},
		{"GET", "/api/sessions/{id}/ride-guide", Data, a.sessionRideGuide},
		{"", "/api/activities/", Data, a.activityDetail},
		{"", "/api/load", Data, a.load},
		{"", "/api/fitness", Data, a.fitness},
		{"", "/api/schedule", Data, a.readOnce((*API).schedule)},
		{"GET", "/api/workouts", Data, a.workouts},
		{"GET", "/api/workouts/plan", Data, a.workoutPlan},
		{"PUT", "/api/workouts/{id}", Data, a.saveWorkout},
		{"DELETE", "/api/workouts/{id}", Data, a.discardWorkout},
		{"POST", "/api/workouts/{id}/match", Data, a.matchWorkout},
		{"POST", "/api/workouts/{id}/max", Data, a.decideMax},
		{"PUT", "/api/workouts/{id}/feedback", Data, a.workoutFeedback},
		{"POST", "/api/workouts/swaps/undo", Data, a.undoSwap},
		{"", "/api/sessions/move", Data, a.moveSession},
		{"", "/api/sessions/reflow", Data, a.reflow},
		{"", "/api/plan/chat", Data, a.chat},
		{"", "/api/schedule/combined", Data, a.combinedSchedule},
		{"", "/api/plan/apply", Data, a.applyPlan},
		{"", "/api/plan/week", Data, a.durable("week", weekJobKey, a.generateWeek)},
		{"", "/api/plan/fill", Data, a.fillPlan},
		{"", "/api/plan/fill/status", Data, a.fillStatus},
		{"", "/api/plan/revision", Data, a.planRevision},
		{"", "/api/plan/revision/decide", Data, a.durable("revision_decide", nil, a.decideRevision)},
		{"", "/api/readiness", Data, a.readiness},
		{"", "/api/shifts", Data, a.shifts},
		{"GET", "/api/training-times", Data, a.trainingTimes},
		{"PUT", "/api/training-times", Data, a.saveTrainingTimes},
		{"", "/api/garmin/status", Data, a.garminStatus},
		{"", "/api/garmin/login", Self, a.garminLogin},
		{"", "/api/garmin/logout", Self, a.garminLogout},
		{"", "/api/garmin/mfa", Self, a.garminMFA},
		{"", "/api/garmin/sync", Data, a.garminSync},
		{"", "/api/garmin/backfill", Data, a.garminBackfill},
		{"", "/api/garmin/import", Data, a.garminImport},
		{"GET", "/api/withings/callback", Public, a.withingsCallback},
		{"GET", "/api/withings/status", Self, a.withingsStatus},
		{"POST", "/api/withings/start", Self, a.withingsStart},
		{"POST", "/api/withings/finish", Self, a.withingsFinish},
		{"POST", "/api/withings/sync", Self, a.withingsSync},
		{"POST", "/api/withings/disconnect", Self, a.withingsDisconnect},
		{"GET", "/api/calendar/callback", Public, a.calendarCallback},
		{"GET", "/api/calendar/status", Self, a.calendarStatus},
		{"POST", "/api/calendar/start", Self, a.calendarStart},
		{"POST", "/api/calendar/finish", Self, a.calendarFinish},
		{"POST", "/api/calendar/sync", Self, a.calendarSyncNow},
		{"GET", "/api/calendar/calendars", Self, a.calendarList},
		{"POST", "/api/calendar/calendars", Self, a.calendarChoose},
		{"POST", "/api/calendar/disconnect", Self, a.calendarDisconnect},
		{"GET", "/api/report", Data, a.readOnce((*API).report)},
		// Self: whose phone gets a notification is its owner's decision.
		{"GET", "/api/notify", Self, a.notifyStatus},
		{"POST", "/api/notify", Self, a.notifyCreate},
		{"POST", "/api/notify/test", Self, a.notifyTest},
		{"POST", "/api/notify/off", Self, a.notifyOff},
		{"", "/api/planner/status", AnyUser, a.plannerStatus},
		{"", "/api/blocks", Data, a.blocks},
		{"", "/api/blocks/preview", Data, a.durable("block_preview", blockJobKey, a.previewBlock)},
		{"", "/api/blocks/restart", Data, a.durable("block_build", blockJobKey, a.restartBlock)},
		{"PUT", "/api/blocks/intent", Data, a.saveBlockIntent},
		{"", "/api/fluid", Data, a.fluidIntake},
		{"", "/api/fluid/manual", Data, a.manualIntake},
		{"", "/api/fluid/push", Data, a.pushHydration},
		{"DELETE", "/api/fluid/drinks/{id}", Data, a.deleteDrink},
		{"PUT", "/api/fluid/strengths", Data, a.saveDrinkStrengths},
		{"GET", "/api/nutrition/diary", Private, a.diaryDay},
		{"GET", "/api/nutrition/week", Private, a.diaryWeek},
		{"GET", "/api/nutrition/trend", Private, a.diaryTrend},
		{"PUT", "/api/nutrition/diary/{id}", Private, a.saveDiaryEntry},
		{"GET", "/api/nutrition/profile", Self, a.nutritionProfile},
		{"PUT", "/api/nutrition/profile", Self, a.saveNutritionProfile},
		{"GET", "/api/nutrition/planned", Self, a.plannedMeals},
		// Self: what is asked is about one's own diary.
		{"POST", "/api/nutrition/adjust", Self, a.adjustMeal},
		{"POST", "/api/nutrition/adjust/ready", Self, a.readyMealChat},
		{"PUT", "/api/nutrition/matches", AnyUser, a.saveFoodMatch},
		{"GET", "/api/nutrition/barcode/{id}", AnyUser, a.barcodeFood},
		// Foods are the household's; the handlers let people change their own.
		{"GET", "/api/nutrition/foods", AnyUser, a.searchFoods},
		{"GET", "/api/nutrition/meals", AnyUser, a.savedMeal},
		{"PUT", "/api/nutrition/meals/{id}", AnyUser, a.saveMeal},
		{"GET", "/api/nutrition/recipes", AnyUser, a.findRecipes},
		{"GET", "/api/nutrition/recipes/{id}", AnyUser, a.recipeFood},
		{"PUT", "/api/nutrition/foods/{id}", AnyUser, a.saveCustomFood},
		{"DELETE", "/api/nutrition/foods/{id}", AnyUser, a.deleteCustomFood},
		{"PUT", "/api/fluid/unit", Data, a.saveFluidUnit},
		{"", "/api/spend", Data, a.spend},
		{"GET", "/api/scheduler/status", AnyUser, a.schedulerStatus},
		{"POST", "/api/scheduler/run", Admin, a.schedulerRun},
		{"", "/api/onboarding/state", Data, a.readOnce((*API).onboardingState)},
		{"", "/api/onboarding/chat", Data, a.onboardingChat},
		{"", "/api/onboarding/complete", Data, a.onboardingComplete},
		{"", "/api/protocols", Data, a.protocols},
		{"", "/api/protocols/custom", Data, a.customProtocols},
		{"", "/api/protocols/custom/", Data, a.customProtocolDetail},
		{"", "/api/protocols/pin", Data, a.pinProtocol},
		{"", "/api/tests", Data, a.tests},
		{"", "/api/tests/", Data, a.testDetail},
		{"", "/api/fitness-profile", Data, a.fitnessProfile},
		{"GET", "/api/prs", Data, a.prList},
		{"POST", "/api/prs/hide", Data, a.prHide},
		{"POST", "/api/prs/results", Data, a.prResultCreate},
		{"DELETE", "/api/prs/results/{id}", Data, a.prResultDelete},
		{"POST", "/api/prs/trackers", Data, a.prTrackerSave},
		{"PUT", "/api/prs/trackers/{id}", Data, a.prTrackerSave},
		{"DELETE", "/api/prs/trackers/{id}", Data, a.prTrackerDelete},
		{"GET", "/api/maintenance", Data, a.maintenanceList},
		{"POST", "/api/maintenance", Data, a.maintenanceSave},
		{"PUT", "/api/maintenance/{id}", Data, a.maintenanceSave},
		{"DELETE", "/api/maintenance/{id}", Data, a.maintenanceDelete},
		{"POST", "/api/maintenance/{id}/done", Data, a.maintenanceDone},
		{"DELETE", "/api/maintenance/{id}/done", Data, a.maintenanceUndo},
		{"GET", "/api/wrapped", Data, a.wrapped},
		{"", "/api/venues", Data, a.venues},
		{"", "/api/reconcile", Data, a.reconcile},
		{"", "/api/link", Data, a.link},
		{"", "/api/compliance", Data, a.compliance},
		{"", "/api/assessment", Data, a.assessment},
		{"", "/api/assessment/run", Data, a.durable("assessment", nil, a.runAssessment)},
		{"", "/api/jobs", Data, a.jobs},
		{"", "/api/jobs/", Data, a.jobs},
		{"", "/api/plan/audit", Data, a.readOnce((*API).planAudit)},
		{"", "/api/archive", Data, a.archive},
		{"", "/api/preferences", Data, a.preferences},
		{"GET", "/api/plan/season", Data, a.season},
		{"", "/api/sessions/edit", Data, a.editSession},
		{"", "/api/availability", Data, a.availability},
		{"", "/api/events", Data, a.events},
		{"", "/api/events/", Data, a.eventDetail},
		{"PUT", "/api/events/{id}/review", Data, a.eventReview},
		{"PUT", "/api/events/{id}/goal", Data, a.setEventGoal},
		{"PUT", "/api/events/{id}/fixes", Data, a.dismissFix},
		{"POST", "/api/plan/tests", Data, a.planGoalTest},
		{"", "/api/goals", Data, a.goals},
		{"", "/api/goals/", Data, a.goalDetail},
	}
}

// Routes builds the handler: every route through the guard, plus headers.
func (a *API) Routes() http.Handler {
	mux := http.NewServeMux()
	for _, rt := range a.routeTable() {
		mux.Handle(rt.key(), a.guard(rt))
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Not found"})
	})
	return securityHeaders(mux)
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		defer func() {
			if p := recover(); p != nil {
				log.Printf("panic serving %s %s: %v\n%s", r.Method, r.URL.Path, p, debug.Stack())
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
			}
		}()
		next.ServeHTTP(w, r)
	})
}

type ctxKey int

const (
	callerKey ctxKey = iota + 1
	targetKey
	ipKey
	tokenKey
)

// userID is the user a request is about, as resolved by the guard. A request
// that did not pass the guard has none, and that is a bug: failing loudly
// beats quietly serving user 1's data, which is what this did before sign-in.
func userID(r *http.Request) int {
	if v, ok := r.Context().Value(targetKey).(int); ok {
		return v
	}
	panic("userID: request did not pass the access guard")
}

// caller is the signed-in account, or nil on public routes.
func caller(r *http.Request) *Account {
	a, _ := r.Context().Value(callerKey).(*Account)
	return a
}

func clientIP(r *http.Request) string { s, _ := r.Context().Value(ipKey).(string); return s }

// WithUser marks a request as already authorised for uid. For tests and for
// internal calls that run outside HTTP.
func WithUser(r *http.Request, uid int) *http.Request {
	acct := &Account{ID: uid, Active: true}
	ctx := context.WithValue(r.Context(), callerKey, acct)
	return r.WithContext(context.WithValue(ctx, targetKey, uid))
}

func isRead(m string) bool { return m == http.MethodGet || m == http.MethodHead }

func (a *API) guard(rt Route) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limit := int64(maxBody)
		if rt.Pattern == "/api/garmin/import" {
			limit = MaxImportBytes + 1<<20 // the file plus the form around it
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		if !a.demoCheck(rt, w, r) {
			return
		}
		ctx, d := a.authorize(rt, r)
		if d != nil {
			if d.status == http.StatusInternalServerError {
				log.Printf("auth: %s %s: %s", r.Method, r.URL.Path, d.msg)
				d.msg = "Something went wrong"
			}
			writeJSON(w, d.status, map[string]string{"error": d.msg})
			return
		}
		rt.h(w, r.WithContext(ctx))
	})
}

// Denial is why the guard refused a request.
type Denial struct {
	status int
	msg    string
}

func (d *Denial) Status() int     { return d.status }
func (d *Denial) Message() string { return d.msg }

// Denials the guard can give. The access matrix test compares against these.
const (
	MsgSignIn     = "Sign in first"
	MsgCSRF       = "Missing " + CSRFHeader + " header"
	MsgAdminOnly  = "Administrators only"
	MsgOwnerOnly  = "Only the account's owner can do that"
	MsgOwnData    = "You can only change your own data"
	MsgNoSuchUser = "No such user"
	MsgPrivate    = "This food diary is private"
)

// authorize decides a request without running it: the context the handler
// will see, or why it is refused.
func (a *API) authorize(rt Route, r *http.Request) (context.Context, *Denial) {
	cfg := a.Auth
	ctx := context.WithValue(r.Context(), ipKey, auth.ClientIP(r, cfg.ForwardedHops))

	if !isRead(r.Method) && r.Header.Get(CSRFHeader) != CSRFValue {
		return nil, &Denial{http.StatusForbidden, MsgCSRF}
	}
	if rt.Policy == Public {
		return ctx, nil
	}

	var token string
	if c, err := r.Cookie(cfg.CookieName); err == nil {
		token = c.Value
	}
	me, err := a.sessionAccount(ctx, token)
	if err != nil {
		return nil, &Denial{http.StatusInternalServerError, "session lookup: " + err.Error()}
	}
	if me == nil {
		return nil, &Denial{http.StatusUnauthorized, MsgSignIn}
	}
	ctx = context.WithValue(ctx, callerKey, me)
	ctx = context.WithValue(ctx, tokenKey, token)

	target := me.ID
	switch rt.Policy {
	case AnyUser:
	case Admin:
		if !me.Admin {
			return nil, &Denial{http.StatusForbidden, MsgAdminOnly}
		}
	case Data, Self, Private:
		if v := r.URL.Query().Get("user"); v != "" {
			id, err := strconv.Atoi(v)
			if err != nil || !a.userExists(id) {
				return nil, &Denial{http.StatusNotFound, MsgNoSuchUser}
			}
			target = id
		}
		switch {
		case target == me.ID:
		case rt.Policy == Self:
			return nil, &Denial{http.StatusForbidden, MsgOwnerOnly}
		case rt.Policy == Private:
			if !isRead(r.Method) || !a.diaryShared(target) {
				return nil, &Denial{http.StatusForbidden, MsgPrivate}
			}
		case !isRead(r.Method) && !me.Admin:
			return nil, &Denial{http.StatusForbidden, MsgOwnData}
		}
	default:
		return nil, &Denial{http.StatusInternalServerError, "route without a policy: " + rt.key()}
	}
	return context.WithValue(ctx, targetKey, target), nil
}

// RouteInfo describes one route for the access matrix test.
type RouteInfo struct {
	Method, Pattern string
	Policy          Policy
}

// RouteInfos lists every route with its policy.
func (a *API) RouteInfos() []RouteInfo {
	var out []RouteInfo
	for _, rt := range a.routeTable() {
		out = append(out, RouteInfo{rt.Method, rt.Pattern, rt.Policy})
	}
	return out
}

// Authorize is authorize for the access matrix test, by route.
func (a *API) Authorize(ri RouteInfo, r *http.Request) (target int, d *Denial) {
	for _, rt := range a.routeTable() {
		if rt.Method == ri.Method && rt.Pattern == ri.Pattern {
			ctx, d := a.authorize(rt, r)
			if d != nil {
				return 0, d
			}
			t, _ := ctx.Value(targetKey).(int)
			return t, nil
		}
	}
	return 0, &Denial{http.StatusNotFound, "no such route"}
}

func (a *API) userExists(id int) bool {
	for _, u := range a.S.Users() {
		if u.ID == id {
			return true
		}
	}
	return false
}

// sessionAccount returns the active account behind a session token, or nil.
// Sessions end after IdleTTL unused or AbsoluteTTL in total.
func (a *API) sessionAccount(ctx context.Context, token string) (*Account, error) {
	cfg := a.Auth
	if token == "" || len(token) > 100 {
		return nil, nil
	}
	h := auth.HashToken(token)
	uid, expires, lastSeen, err := cfg.Store.Session(ctx, h)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	now := cfg.now()
	if !now.Before(expires) || now.Sub(lastSeen) > cfg.IdleTTL {
		cfg.Store.DeleteSession(ctx, h) //nolint:errcheck
		return nil, nil
	}
	if now.Sub(lastSeen) > time.Minute {
		cfg.Store.TouchSession(ctx, h, now) //nolint:errcheck
	}
	acct, err := cfg.Store.Account(ctx, uid)
	if errors.Is(err, ErrNotFound) || (err == nil && !acct.Active) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &acct, nil
}

func (a *API) setCookie(w http.ResponseWriter, token string, maxAge int) {
	cfg := a.Auth
	http.SetCookie(w, &http.Cookie{Name: cfg.CookieName, Value: token, Path: cfg.CookiePath,
		MaxAge: maxAge, HttpOnly: true, Secure: cfg.Secure, SameSite: http.SameSiteLaxMode})
}

func (a *API) audit(r *http.Request, action, ttype, tid string, detail map[string]any) {
	e := AuditEntry{At: a.Auth.now(), Action: action, TargetType: ttype, TargetID: tid,
		IP: clientIP(r), Detail: detail}
	if me := caller(r); me != nil {
		e.ActorID = me.ID
	}
	if err := a.Auth.Store.Audit(r.Context(), e); err != nil {
		log.Printf("audit: writing %s: %v", action, err)
	}
}

func readBody(r *http.Request, v any) bool {
	return json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(v) == nil
}

// ------------------------------------------------------------- sign-in --

func (a *API) login(w http.ResponseWriter, r *http.Request) {
	cfg := a.Auth
	var in struct{ Username, Password string }
	if !readBody(r, &in) || in.Username == "" || in.Password == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Username and password are required"})
		return
	}
	ctx := r.Context()
	ip := clientIP(r)
	name := strings.ToLower(strings.TrimSpace(in.Username))
	if len(name) > 64 {
		name = name[:64]
	}
	if wait := cfg.LoginByIP.RetryAfter(ip); wait > 0 {
		a.throttled(w, r, name, wait)
		return
	}
	if wait := cfg.LoginByUser.RetryAfter(name); wait > 0 {
		cfg.LoginByIP.Hit(ip)
		a.throttled(w, r, name, wait)
		return
	}
	cfg.LoginByIP.Hit(ip)
	id, hash, active, err := cfg.Store.PasswordHash(ctx, name)
	if err != nil && !errors.Is(err, ErrNotFound) {
		log.Printf("auth: login lookup: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
		return
	}
	if !active {
		hash = ""
	}
	// Always verify, even for an unknown user, so timing reveals nothing.
	if !auth.Verify(hash, in.Password) {
		cfg.LoginByUser.Hit(name)
		a.audit(r, "login.failed", "user", "", map[string]any{"username": name})
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Invalid username or password"})
		return
	}
	cfg.LoginByUser.Reset(name)
	token, err := auth.NewToken()
	if err == nil {
		now := cfg.now()
		ua := r.UserAgent()
		if len(ua) > 200 {
			ua = ua[:200]
		}
		err = cfg.Store.CreateSession(ctx, auth.HashToken(token), id, ua, now, now.Add(cfg.AbsoluteTTL))
	}
	if err != nil {
		log.Printf("auth: creating session: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
		return
	}
	cfg.Store.TouchLogin(ctx, id, cfg.now()) //nolint:errcheck
	acct, _ := cfg.Store.Account(ctx, id)
	r = r.WithContext(context.WithValue(ctx, callerKey, &acct))
	a.audit(r, "login.succeeded", "user", strconv.Itoa(id), nil)
	a.setCookie(w, token, int(cfg.AbsoluteTTL.Seconds()))
	writeJSON(w, http.StatusOK, acct)
}

func (a *API) throttled(w http.ResponseWriter, r *http.Request, name string, wait int) {
	a.audit(r, "login.throttled", "user", "", map[string]any{"username": name})
	w.Header().Set("Retry-After", strconv.Itoa(wait))
	writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "Too many attempts; try again in a few minutes"})
}

func (a *API) logout(w http.ResponseWriter, r *http.Request) {
	if tok, _ := r.Context().Value(tokenKey).(string); tok != "" {
		a.Auth.Store.DeleteSession(r.Context(), auth.HashToken(tok)) //nolint:errcheck
	}
	a.setCookie(w, "", -1)
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) logoutEverywhere(w http.ResponseWriter, r *http.Request) {
	tok, _ := r.Context().Value(tokenKey).(string)
	me := caller(r)
	if err := a.Auth.Store.DeleteSessions(r.Context(), me.ID, auth.HashToken(tok)); err != nil {
		log.Printf("auth: logout everywhere: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
		return
	}
	a.audit(r, "sessions.revoked", "user", strconv.Itoa(me.ID), nil)
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) me(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, caller(r))
}

func (a *API) changePassword(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if !readBody(r, &in) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Current and new password are required"})
		return
	}
	ctx := r.Context()
	me := caller(r)
	_, hash, _, err := a.Auth.Store.PasswordHash(ctx, me.Username)
	if err != nil || !auth.Verify(hash, in.Current) {
		a.audit(r, "password.change_failed", "user", strconv.Itoa(me.ID), nil)
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "The current password is wrong"})
		return
	}
	newHash, err := auth.Hash(in.New)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := a.Auth.Store.SetPassword(ctx, me.ID, newHash); err != nil {
		log.Printf("auth: set password: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
		return
	}
	// Every other session ends: a changed password is often a response to
	// a lost phone.
	tok, _ := ctx.Value(tokenKey).(string)
	a.Auth.Store.DeleteSessions(ctx, me.ID, auth.HashToken(tok)) //nolint:errcheck
	a.audit(r, "password.changed", "user", strconv.Itoa(me.ID), nil)
	w.WriteHeader(http.StatusNoContent)
}

// --------------------------------------------------------------- admin --

func (a *API) adminListUsers(w http.ResponseWriter, r *http.Request) {
	list, err := a.Auth.Store.Accounts(r.Context())
	if err != nil {
		log.Printf("admin: list users: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// ValidUsername: lower-case letters, digits, dot, dash, underscore; 2-32.
func ValidUsername(s string) bool {
	if len(s) < 2 || len(s) > 32 {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func (a *API) adminCreateUser(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Username string `json:"username"`
		Name     string `json:"name"`
		Password string `json:"password"`
		Admin    bool   `json:"admin"`
	}
	if !readBody(r, &in) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request"})
		return
	}
	in.Username = strings.ToLower(strings.TrimSpace(in.Username))
	in.Name = strings.TrimSpace(in.Name)
	if !ValidUsername(in.Username) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Username: 2-32 lower-case letters, digits, . - _"})
		return
	}
	if in.Name == "" || len(in.Name) > 80 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Name: 1-80 characters"})
		return
	}
	hash, err := auth.Hash(in.Password)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	id, err := a.Auth.Store.CreateAccount(r.Context(), in.Username, in.Name, in.Admin, hash)
	if errors.Is(err, ErrUsernameTaken) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "That username is taken"})
		return
	}
	if err != nil {
		log.Printf("admin: create user: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
		return
	}
	a.audit(r, "user.created", "user", strconv.Itoa(id), map[string]any{"username": in.Username, "admin": in.Admin})
	acct, _ := a.Auth.Store.Account(r.Context(), id)
	writeJSON(w, http.StatusCreated, acct)
}

func (a *API) pathUser(w http.ResponseWriter, r *http.Request) (Account, bool) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err == nil {
		acct, err2 := a.Auth.Store.Account(r.Context(), id)
		if err2 == nil {
			return acct, true
		}
		if !errors.Is(err2, ErrNotFound) {
			log.Printf("admin: load user: %v", err2)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
			return Account{}, false
		}
	}
	writeJSON(w, http.StatusNotFound, map[string]string{"error": "No such user"})
	return Account{}, false
}

// activeAdmins counts admins who can still sign in.
func (a *API) activeAdmins(ctx context.Context) (int, error) {
	list, err := a.Auth.Store.Accounts(ctx)
	n := 0
	for _, x := range list {
		if x.Admin && x.Active {
			n++
		}
	}
	return n, err
}

func (a *API) adminUpdateUser(w http.ResponseWriter, r *http.Request) {
	target, ok := a.pathUser(w, r)
	if !ok {
		return
	}
	var in struct {
		Name   *string `json:"name"`
		Admin  *bool   `json:"admin"`
		Active *bool   `json:"active"`
	}
	if !readBody(r, &in) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request"})
		return
	}
	ctx := r.Context()
	// Never leave the app without an administrator who can sign in.
	losesAdmin := target.Admin && target.Active &&
		((in.Admin != nil && !*in.Admin) || (in.Active != nil && !*in.Active))
	if losesAdmin {
		if n, err := a.activeAdmins(ctx); err != nil || n <= 1 {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "That would leave no administrator"})
			return
		}
	}
	var err error
	detail := map[string]any{}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" || len(name) > 80 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Name: 1-80 characters"})
			return
		}
		err = errors.Join(err, a.Auth.Store.SetName(ctx, target.ID, name))
		detail["name"] = name
	}
	if in.Admin != nil {
		err = errors.Join(err, a.Auth.Store.SetAdmin(ctx, target.ID, *in.Admin))
		detail["admin"] = *in.Admin
	}
	if in.Active != nil {
		err = errors.Join(err, a.Auth.Store.SetActive(ctx, target.ID, *in.Active))
		if !*in.Active {
			err = errors.Join(err, a.Auth.Store.DeleteSessions(ctx, target.ID, ""))
		}
		detail["active"] = *in.Active
	}
	if err != nil {
		log.Printf("admin: update user: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
		return
	}
	a.audit(r, "user.updated", "user", strconv.Itoa(target.ID), detail)
	acct, _ := a.Auth.Store.Account(ctx, target.ID)
	writeJSON(w, http.StatusOK, acct)
}

func (a *API) adminResetPassword(w http.ResponseWriter, r *http.Request) {
	target, ok := a.pathUser(w, r)
	if !ok {
		return
	}
	var in struct {
		Password string `json:"password"`
	}
	if !readBody(r, &in) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request"})
		return
	}
	hash, err := auth.Hash(in.Password)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	ctx := r.Context()
	if err := errors.Join(a.Auth.Store.SetPassword(ctx, target.ID, hash),
		a.Auth.Store.DeleteSessions(ctx, target.ID, "")); err != nil {
		log.Printf("admin: reset password: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
		return
	}
	a.audit(r, "user.password_reset", "user", strconv.Itoa(target.ID), nil)
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) adminAudit(w http.ResponseWriter, r *http.Request) {
	limit := 200
	if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && v > 0 && v <= 1000 {
		limit = v
	}
	list, err := a.Auth.Store.AuditLog(r.Context(), limit)
	if err != nil {
		log.Printf("admin: audit: %v", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Something went wrong"})
		return
	}
	writeJSON(w, http.StatusOK, list)
}
