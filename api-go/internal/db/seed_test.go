package db

import (
	"log"

	"workout-tracker/internal"
)

// SeedUsers creates two test athletes on an empty database. Test-only: the
// app creates accounts with the create-user command or the admin page.
//
// Users are the one thing the app cannot start without — every handler is
// scoped to a user id, and Garmin sync, onboarding and planning all key off
// this list. In demo mode the generator produced them; against Postgres the
// table starts empty, so first boot has to establish them or the app comes up
// with no accounts and nothing to click.
//
// This runs only when the table is empty. Once someone has been through
// onboarding, their edited profile is the truth and must not be reset by a
// redeploy.
func (s *Store) SeedUsers() {
	var n int
	if err := s.conn.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n); err != nil {
		log.Printf("db: SeedUsers: counting: %v", err)
		return
	}
	if n > 0 {
		return
	}

	// About 4,300 ft. Everything else here is a starting point that
	// onboarding overwrites — the work hours and weekly volume the user
	// actually confirms are what end up mattering.
	users := []internal.User{
		{ID: 1, Username: "jordan", Name: "Jordan", Role: "admin",
			Timezone: "America/Denver", HomeAltitudeM: 1609, ShiftWorker: false,
			WorkStart: "09:00", WorkEnd: "17:00", Units: "imperial",
			Experience: "experienced", TypicalWeeklyHours: 10},
		{ID: 2, Username: "alex", Name: "Alex", Role: "admin",
			Timezone: "America/Denver", HomeAltitudeM: 1609, ShiftWorker: true,
			Units: "imperial", Experience: "experienced", TypicalWeeklyHours: 8},
	}
	for _, u := range users {
		s.SaveUser(u)
	}

	// Ids 1 and 2 are taken; make sure the shared counter starts past them.
	s.SeedIDCounter()
	log.Printf("db: seeded %d users on empty database", len(users))
}
