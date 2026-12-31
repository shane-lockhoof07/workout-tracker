package internal

import (
	"errors"
	"log"
	"net/http"
	"slices"
)

// EditReads are the reads to start from when what was read is changed and
// saved again, or decides what is deleted. Each answers with an error when the
// read failed or was cut short. Their namesakes without "Read" are for showing
// things: they log a failure and hand over what they have, and saving that
// would lose the rest.
type EditReads interface {
	ReadActivities(userID int) ([]Activity, error)
	ReadSessions(userID int) ([]PlannedSession, error)
	ReadMetrics(userID int) ([]DailyMetric, error)
	ReadBlocks(userID int) ([]CalendarBlock, error)
	ReadTests(userID int) ([]TestResult, error)
	ReadArchivedTests(userID int) ([]string, error)
	ReadCustomProtocols(userID int) ([]CustomProtocol, error)
	ReadRefs(userID int) (AthleteRefs, error)
	ReadPreferences(userID int) (PlanPreferences, error)
	ReadBikeSetup(userID int) (BikeSetup, error)
}

// errNotRead is what the athlete is told when one of those reads fails.
var errNotRead = errors.New("your data could not be read, so the change was not made; try again")

// notRead logs why a read failed and returns errNotRead in its place.
func notRead(uid int, err error) error {
	log.Printf("user %d: read failed, change not made: %v", uid, err)
	return errNotRead
}

func readFailed(w http.ResponseWriter, uid int, err error) {
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": notRead(uid, err).Error()})
}

// readTraining reads both lists that linking changes together.
func (a *API) readTraining(uid int) ([]Activity, []PlannedSession, error) {
	acts, err := a.S.ReadActivities(uid)
	if err != nil {
		return nil, nil, err
	}
	sessions, err := a.S.ReadSessions(uid)
	return acts, sessions, err
}

// readTestsLive is testsLive for deciding a reference value.
func (a *API) readTestsLive(uid int) ([]TestResult, error) {
	tests, err := a.S.ReadTests(uid)
	if err != nil {
		return nil, err
	}
	archived, err := a.S.ReadArchivedTests(uid)
	if err != nil {
		return nil, err
	}
	all, err := a.withPRResults(uid, slices.Clone(tests))
	if err != nil {
		return nil, err
	}
	return liveTests(all, archived), nil
}
