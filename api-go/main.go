// Command api-go serves the workout tracker API.
//
// Two storage modes:
//
//   - Postgres, when DATABASE_URL is set. What the deployment uses. State
//     survives restarts, which is the whole point — a redeploy must not lose
//     the events, goals and plans someone entered.
//   - In-memory demo data otherwise. Generated at startup, lost on exit. This
//     is for local development, where a clean slate every run is a feature.
//
// The two are interchangeable behind internal.Store, so nothing above this
// file knows which one it is talking to.
package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"workout-tracker/demo"
	"workout-tracker/internal"
	"workout-tracker/internal/ai"
	"workout-tracker/internal/auth"
	"workout-tracker/internal/crypto"
	"workout-tracker/internal/db"
	"workout-tracker/internal/updater"
)

// version is set when a release is built (-ldflags "-X main.version=v1.2.3").
var version = "dev"

func main() {
	if len(os.Args) > 1 {
		os.Exit(runCommand(os.Args[1], os.Args[2:]))
	}
	serve()
}

// runCommand runs a one-off subcommand and returns the exit code. Connection
// strings come from the environment, never the command line, so passwords do
// not show up in process listings or shell history.
func runCommand(name string, args []string) int {
	switch name {
	case "serve":
		serve()
		return 0
	case "version":
		fmt.Println(version)
		return 0
	case "verify":
		// Compares two databases table by table: exact row counts plus a
		// checksum of every row. Used after moving the data to a new server.
		//   SOURCE_DATABASE_URL  the database copied from
		//   DATABASE_URL         the database copied to
		src, dst := os.Getenv("SOURCE_DATABASE_URL"), db.DSN()
		if src == "" || dst == "" {
			log.Printf("verify: set SOURCE_DATABASE_URL and DATABASE_URL")
			return 2
		}
		from, err := db.Open(src)
		if err != nil {
			log.Printf("verify: source: %v", err)
			return 1
		}
		defer from.Close()
		to, err := db.Open(dst)
		if err != nil {
			log.Printf("verify: target: %v", err)
			return 1
		}
		defer to.Close()
		if err := db.Verify(context.Background(), from, to, os.Stdout); err != nil {
			log.Printf("verify: %v", err)
			return 1
		}
		return 0
	case "new-master-key":
		// For WT_MASTER_KEYS: "1:<this>". Add "2:<new>" later and run
		// reencrypt to rotate.
		fmt.Println(crypto.NewKey())
		return 0
	case "reencrypt":
		conn, err := db.Connect(db.DSN())
		if err != nil {
			log.Printf("reencrypt: %v", err)
			return 1
		}
		defer conn.Close()
		keys, err := crypto.Parse(os.Getenv("WT_MASTER_KEYS"))
		if err != nil || !keys.Configured() {
			log.Printf("reencrypt: WT_MASTER_KEYS must be set (%v)", err)
			return 2
		}
		n, err := (&ai.Store{DB: conn, Keys: keys}).Reencrypt(context.Background())
		if err != nil {
			log.Printf("reencrypt: %v", err)
			return 1
		}
		topics, err := (&db.Notify{DB: conn}).Reencrypt(context.Background(), keys)
		if err != nil {
			log.Printf("reencrypt: %v", err)
			return 1
		}
		fmt.Printf("re-encrypted %d key(s) and %d notification topic(s) with master key %d\n", n, topics, keys.Current())
		return 0
	case "create-user", "set-password", "set-admin":
		return accountCommand(name, args)
	default:
		log.Printf("unknown command %q (commands: serve, version, verify, create-user, set-password, set-admin, new-master-key, reencrypt)", name)
		return 2
	}
}

func serve() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	resolveTimezone()

	now := time.Now()

	// LIVE_USERS names accounts whose data comes from Garmin. Those start
	// empty: generated history sitting alongside real history makes it
	// impossible to tell which numbers are real, which defeats the point of
	// syncing at all.
	live := parseLiveUsers(os.Getenv("LIVE_USERS"))

	start := time.Now()
	store, authStore := openStore(now, live)
	log.Printf("store ready in %v", time.Since(start).Round(time.Millisecond))
	for _, u := range store.Users() {
		// Under Postgres nothing is generated, so "demo" would be a lie; the
		// distinction that still matters is whether Garmin has synced yet.
		mode := "stored"
		acts, err := store.FindActivities(u.ID, internal.ActivityFilter{Brief: true})
		if err != nil {
			log.Printf("  %-6s reading activities: %v", u.Name, err)
		}
		switch {
		case db.DSN() == "" && !live[u.ID]:
			mode = "demo"
		case len(acts) == 0:
			mode = "LIVE — awaiting Garmin sync"
		}
		log.Printf("  %-6s %-28s %d activities, %d planned sessions",
			u.Name, mode, len(acts), len(store.Sessions(u.ID)))
	}

	// Names and contact details are stripped before anything reaches a model
	// provider. REDACT_PII=false turns that off; see internal/redact.go for
	// what it removes and, as importantly, what it deliberately keeps.
	redact := os.Getenv("REDACT_PII") != "false"
	api := &internal.API{
		S: store, RedactPII: redact,
		Persistent:  db.DSN() != "",
		Fills:       internal.NewFillTracker(),
		Revisions:   internal.NewRevisionStore(),
		Jobs:        internal.NewJobRunner(store),
		Auth:        authConfig(authStore),
		AI:          aiStore(store),
		Library:     libraryStore(store),
		Workouts:    workoutStore(store),
		PRs:         prStore(store, live),
		Maintenance: maintenanceStore(store, live),
		Drinks:      drinkStore(store),
		Calls:       callStore(store),
		Nutrition:   nutritionStore(store),
	}
	if pg, ok := store.(*db.Store); ok {
		// Phone notifications go through ntfy.sh, or the server NTFY_URL names.
		// Their topics are sealed with the same master keys as the AI keys.
		server := strings.TrimRight(strings.TrimSpace(os.Getenv("NTFY_URL")), "/")
		if server == "" {
			server = "https://ntfy.sh"
		}
		api.Notify = &internal.Notifier{Store: &db.Notify{DB: pg.Conn()}, Keys: api.AI.Keys, Server: server}
	}
	if db.DSN() == "" {
		api.Meals = internal.DemoMeals{}
	}
	// The household's meal planner, whose meals wait in the food diary to be
	// confirmed. The token is made there with "meal-planner ha-token <name>".
	switch u, t := strings.TrimSpace(os.Getenv("MEALPLANNER_URL")), strings.TrimSpace(os.Getenv("MEALPLANNER_TOKEN")); {
	case u != "" && t != "":
		api.Meals = internal.NewMealPlanner(u, t)
		log.Printf("nutrition: planned meals come from %s", u)
	case u != "" || t != "":
		log.Printf("nutrition: MEALPLANNER_URL and MEALPLANNER_TOKEN go together; planned meals are off")
	}
	// Go lays out each week and the model writes it up (internal/structure.go,
	// internal/write.go). PLANNER_MODE=full has the model write whole weeks,
	// as before.
	api.SplitWeeks = os.Getenv("PLANNER_MODE") != "full"
	if redact {
		log.Printf("PII redaction ON for outbound model calls")
	} else {
		log.Printf("PII redaction OFF — names will be sent to model providers")
	}

	// Real Garmin data when the service is configured; demo data otherwise.
	// Every garmin route reports which mode it is in rather than failing
	// obscurely.
	if url := os.Getenv("PLANNER_SERVICE_URL"); url != "" {
		api.Planner = internal.NewPlannerClient(url)
		// Record what every model call costs. Without this only the routes
		// that produce a saved artefact were accounted for, and the most
		// expensive one — the multi-turn onboarding chat — produced none.
		api.Planner.OnUsage = api.RecordPlannerUsage
		api.Planner.OnCall = api.RecordCalls
		api.Planner.Resolve = api.ResolveAI
		if _, err := api.Planner.Health(); err != nil {
			log.Printf("planner at %s not reachable yet: %v", url, err)
		} else {
			log.Printf("planner ready at %s", url)
		}
		if api.AI == nil {
			log.Printf("  no AI settings (in-memory store): AI paths use the deterministic planner")
		} else {
			for _, route := range ai.RouteNames() {
				if specs, err := api.AI.Attempts(context.Background(), route); err != nil {
					log.Printf("  %-11s %v", route, err)
				} else {
					log.Printf("  %-11s %v (%s)", route, specs, specs[0].Source)
				}
			}
		}
	} else {
		log.Printf("no planner configured — AI paths use the deterministic fallback")
	}

	if url := os.Getenv("GARMIN_SERVICE_URL"); url != "" {
		api.Garmin = internal.NewGarminClient(url)
		log.Printf("garmin service configured at %s", url)
		if h, err := api.Garmin.Health(); err != nil {
			log.Printf("  not reachable yet: %v", err)
		} else if auth, _ := h["authenticated"].(bool); auth {
			log.Printf("  authenticated as %v", h["username"])
		} else {
			log.Printf("  reachable but not logged in — POST /api/garmin/login")
		}
	} else {
		log.Printf("demo mode (set GARMIN_SERVICE_URL for real data)")
	}
	// Daily Garmin sync, then the weekly assessment on the day it is due.
	// The assessment deliberately does not run on its own timer: it reads
	// compliance and fitness, both of which come from the sync, so running
	// it first would assess yesterday's data.
	if os.Getenv("SCHEDULER") != "off" {
		api.Scheduler = internal.NewScheduler(api)
		if v := os.Getenv("SYNC_HOUR"); v != "" {
			if h, err := strconv.Atoi(v); err == nil && h >= 0 && h < 24 {
				api.Scheduler.SyncHour = h
			}
		}
		// The hourly catch-up poll. GARMIN_POLL_HOURS=0 turns it off and
		// leaves only the daily pass.
		if v := os.Getenv("GARMIN_POLL_HOURS"); v != "" {
			if h, err := strconv.Atoi(v); err == nil && h >= 0 && h <= 24 {
				api.Scheduler.PollHours = h
			}
		}
		if v := os.Getenv("GARMIN_POLL_DAYS"); v != "" {
			if d, err := strconv.Atoi(v); err == nil && d > 0 && d <= 30 {
				api.Scheduler.PollLookbackDays = d
			}
		}
		if v := os.Getenv("GARMIN_POLL_START"); v != "" {
			if h, err := strconv.Atoi(v); err == nil && h >= 0 && h < 24 {
				api.Scheduler.PollStartHour = h
			}
		}
		if v := os.Getenv("GARMIN_POLL_END"); v != "" {
			if h, err := strconv.Atoi(v); err == nil && h > 0 && h <= 24 {
				api.Scheduler.PollEndHour = h
			}
		}
		api.Scheduler.Start()
	} else {
		log.Printf("scheduler disabled (SCHEDULER=off)")
	}

	// DEMO=true: a public demo on generated data (no database).
	if os.Getenv("DEMO") == "true" {
		if api.Persistent {
			log.Fatalf("DEMO=true needs the in-memory store: unset DATABASE_URL")
		}
		var names []string
		for _, u := range store.Users() {
			names = append(names, u.Username)
		}
		api.Demo = internal.NewDemoConfig(names, demoPassword)
		// Anyone may sign in to the demo over plain http on a laptop.
		log.Printf("demo mode: accounts %v; limits per address apply", names)
	}
	if pg, ok := authStore.(*db.AuthStore); ok {
		go cleanSessions(pg, api.Auth.IdleTTL)
	}
	if api.Calls != nil {
		go cleanCalls(api.Calls)
	}
	api.Updates = &updater.Service{Version: version, Command: os.Getenv("WORKOUT_UPDATE_COMMAND"), BacksUp: true,
		Releases: "https://github.com/shane-lockhoof07/workout-tracker/releases",
		Guide:    "https://github.com/shane-lockhoof07/workout-tracker#update"}
	if u, t := os.Getenv("WORKOUT_UPDATER_URL"), os.Getenv("WORKOUT_UPDATER_TOKEN"); u != "" && t != "" && api.Demo == nil {
		api.Updates.Client = updater.New(u, t)
	}
	handler := api.Routes()

	storage := "in-memory demo data"
	if db.DSN() != "" {
		storage = "postgres"
	}
	log.Printf("%s listening on :%s (%s)", version, port, storage)
	// The intake port: device posts (the coaster) and the connected apps'
	// feed, each with its own tokens. Never routed by the
	// ingress; INTAKE_ADDR=off turns it off.
	if addr := envOr("INTAKE_ADDR", ":8081"); addr != "off" {
		if !api.Persistent {
			log.Printf("intake: off (devices need the database)")
		} else {
			go func() {
				log.Printf("intake listening on %s", addr)
				srv := &http.Server{Addr: addr, Handler: api.IntakeHandler(),
					ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second}
				if err := srv.ListenAndServe(); err != nil {
					log.Fatalf("intake: %v", err)
				}
			}()
		}
	}
	srv := &http.Server{Addr: ":" + port, Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	if err := srv.ListenAndServe(); err != nil {
		log.Fatal(err)
	}
}

// parseLiveUsers reads a comma-separated list of user ids for the in-memory
// demo store: those users start empty instead of with generated history.
func parseLiveUsers(v string) map[int]bool {
	out := map[int]bool{}
	for _, part := range strings.Split(v, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if id, err := strconv.Atoi(part); err == nil {
			out[id] = true
		} else {
			log.Printf("LIVE_USERS: %q is not a user id, ignoring", part)
		}
	}
	return out
}

// authConfig reads the sign-in settings from the environment.
//
//	COOKIE_SECURE=false   allow sign-in over plain http (local development only)
//	COOKIE_PATH           the app's base path (default /workouts/)
//	FORWARDED_HOPS        trusted proxies in front of the API (default 2:
//	                      the ingress and the frontend's nginx)
func authConfig(store internal.AuthStore) *internal.AuthConfig {
	cfg := internal.DefaultAuthConfig(store)
	if os.Getenv("COOKIE_SECURE") == "false" {
		cfg.Secure = false
		log.Printf("auth: COOKIE_SECURE=false: the session cookie may travel over plain http")
	}
	if v := os.Getenv("COOKIE_PATH"); v != "" {
		cfg.CookiePath = v
	}
	if v := os.Getenv("FORWARDED_HOPS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 && n <= 5 {
			cfg.ForwardedHops = n
		}
	}
	return cfg
}

// aiStore is the AI settings store over the app's database, or nil for the
// in-memory demo. WT_MASTER_KEYS ("1:<base64>") encrypts the keys saved in
// the admin page; without it they cannot be saved.
//
// MODELHUB_URL and MODELHUB_TOKEN (an app token from `model-hub client-add
// workout-tracker --role app`) send Ollama calls through model-hub's GPU
// queue, and make it the default for every route. Both or neither.
func aiStore(store internal.Store) *ai.Store {
	pg, ok := store.(*db.Store)
	if !ok {
		return nil
	}
	keys, err := crypto.Parse(os.Getenv("WT_MASTER_KEYS"))
	if err != nil {
		log.Fatalf("WT_MASTER_KEYS: %v", err)
	}
	if !keys.Configured() {
		log.Printf("ai: no WT_MASTER_KEYS: provider keys cannot be saved in the app")
	}
	st := &ai.Store{DB: pg.Conn(), Keys: keys}
	url := strings.TrimRight(strings.TrimSpace(os.Getenv("MODELHUB_URL")), "/")
	token := strings.TrimSpace(os.Getenv("MODELHUB_TOKEN"))
	switch {
	case url != "" && token != "":
		st.Hub = &ai.Hub{URL: url, Token: token}
		log.Printf("ai: Ollama calls go through model-hub at %s", url)
	case url != "" || token != "":
		log.Printf("ai: MODELHUB_URL and MODELHUB_TOKEN go together; model-hub is off")
	}
	return st
}

// libraryStore is the workout library over the app's database, or held in
// memory for the demo (where it starts empty and is lost on exit).
func libraryStore(store internal.Store) internal.LibraryStore {
	if pg, ok := store.(*db.Store); ok {
		return &db.Library{DB: pg.Conn()}
	}
	return internal.NewMemLibrary()
}

// workoutStore is where phone-logged workouts go, as for the library.
func workoutStore(store internal.Store) internal.WorkoutStore {
	if pg, ok := store.(*db.Store); ok {
		return &db.Workouts{DB: pg.Conn()}
	}
	return internal.NewMemWorkouts()
}

// nutritionStore is where the food diary goes, as for the library.
func nutritionStore(store internal.Store) internal.NutritionStore {
	if pg, ok := store.(*db.Store); ok {
		return &db.Nutrition{DB: pg.Conn()}
	}
	return internal.NewDemoNutrition(store.Now())
}

// prStore is where personal records go. The demo starts with some, so the page
// has something to show.
func prStore(store internal.Store, live map[int]bool) internal.PRStore {
	if pg, ok := store.(*db.Store); ok {
		return &db.PRs{DB: pg.Conn()}
	}
	return demo.NewPRs(store.Now(), live)
}

// drinkStore is where coffee strengths go, as for PRs.
func drinkStore(store internal.Store) internal.DrinkStore {
	if pg, ok := store.(*db.Store); ok {
		return &db.Drinks{DB: pg.Conn()}
	}
	return &internal.MemDrinks{}
}

// maintenanceStore is where equipment jobs go, as for PRs.
func maintenanceStore(store internal.Store, live map[int]bool) internal.MaintenanceStore {
	if pg, ok := store.(*db.Store); ok {
		return &db.Maintenance{DB: pg.Conn()}
	}
	return demo.NewMaintenance(store.Now(), live)
}

// callStore is where model calls are logged: only in Postgres.
func callStore(store internal.Store) internal.CallStore {
	if pg, ok := store.(*db.Store); ok {
		return &db.Calls{DB: pg.Conn()}
	}
	return nil
}

// cleanCalls deletes logged model calls past their retention once a day.
func cleanCalls(store internal.CallStore) {
	for {
		if n, err := store.PruneCalls(context.Background(), time.Now().Add(-internal.CallRetention)); err != nil {
			log.Printf("call log: pruning: %v", err)
		} else if n > 0 {
			log.Printf("call log: removed %d old call(s)", n)
		}
		time.Sleep(24 * time.Hour)
	}
}

// cleanSessions deletes expired sessions once a day.
func cleanSessions(store *db.AuthStore, idle time.Duration) {
	for {
		if n, err := store.DeleteExpiredSessions(context.Background(), time.Now(), idle); err != nil {
			log.Printf("auth: cleaning sessions: %v", err)
		} else if n > 0 {
			log.Printf("auth: removed %d expired session(s)", n)
		}
		time.Sleep(24 * time.Hour)
	}
}

// openStore returns the Postgres-backed store when DATABASE_URL is set, and
// generated demo data otherwise, each with its sign-in store.
//
// A configured-but-unreachable database is fatal rather than a fallback to
// demo data. Silently serving generated numbers to someone who expected their
// real training history is worse than not starting: the app would look fine,
// and the first sign of trouble would be a plan built on invented fitness.
func openStore(now time.Time, live map[int]bool) (internal.Store, internal.AuthStore) {
	dsn := db.DSN()
	if dsn == "" {
		log.Printf("no DATABASE_URL: using in-memory demo data (not persisted)")
		mem := demo.NewStore(now, live)
		return mem, demo.NewMemAuth(mem, demoPasswordHash())
	}

	conn, err := db.Connect(dsn)
	if err != nil {
		log.Fatalf("database: %v", err)
	}
	store := db.NewStore(conn)
	// After a restore, make sure new ids start past every existing one.
	store.SeedIDCounter()
	log.Printf("postgres connected; state persists across restarts")
	if n := len(store.Users()); n == 0 {
		log.Printf("no users yet: create the first administrator with `create-user --admin`")
	}
	return store, store.Auth()
}

// demoPassword is the shared password of the in-memory accounts:
// DEMO_PASSWORD, or a random one printed once at startup.
var demoPassword string

func demoPasswordHash() string {
	pw := os.Getenv("DEMO_PASSWORD")
	if pw == "" {
		tok, err := auth.NewToken()
		if err != nil {
			log.Fatalf("demo password: %v", err)
		}
		pw = tok[:16]
		log.Printf("demo accounts (jordan, alex) sign in with password: %s", pw)
	}
	h, err := auth.Hash(pw)
	if err != nil {
		log.Fatalf("DEMO_PASSWORD: %v", err)
	}
	demoPassword = pw
	return h
}

// resolveTimezone pins the process's local zone and logs what it resolved to.
//
// Everything the app calls "today" — the scheduler's 04:00 sync, which week a
// session belongs to, the calendar day an activity happened on — comes from
// time.Local. The container sets TZ, but a missing tzdata makes that fail
// *silently*: Go falls back to UTC, and the only symptom is that evening
// workouts start landing on tomorrow's date. That is a subtle enough bug to be
// worth failing loudly for instead.
//
// So the zone is loaded explicitly and logged. If it cannot be loaded the
// process still starts — refusing to serve would be worse than being an hour
// off — but the log says so plainly rather than leaving it to be inferred from
// wrong dates weeks later.
func resolveTimezone() {
	// APP_TIMEZONE overrides TZ so the zone can be changed without touching
	// how the base image configures the rest of the container.
	name := os.Getenv("APP_TIMEZONE")
	if name == "" {
		name = os.Getenv("TZ")
	}
	if name == "" {
		log.Printf("timezone: neither APP_TIMEZONE nor TZ set — using %s; "+
			"dates will be wrong if this is not the athlete's zone", time.Local)
		return
	}

	loc, err := time.LoadLocation(name)
	if err != nil {
		log.Printf("timezone: WARNING cannot load %q (%v) — falling back to %s. "+
			"Late-evening activities will show on the wrong day. Is tzdata "+
			"installed in the image?", name, err, time.Local)
		return
	}

	time.Local = loc
	log.Printf("timezone: %s (now %s)", name, time.Now().Format("2006-01-02 15:04 MST"))
}
func timeNow() time.Time { return time.Now() }

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
