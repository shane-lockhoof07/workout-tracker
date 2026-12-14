package internal

import (
	"log"
	"net/http"

	"workout-tracker/internal/updater"
)

// updates is never nil: without settings it only knows that this is a
// development build.
func (a *API) updates() *updater.Service {
	if a.Updates == nil {
		return &updater.Service{Version: "dev"}
	}
	return a.Updates
}

func (a *API) updateStatus(w http.ResponseWriter, r *http.Request) {
	v, err := a.updates().View(r.Context())
	if err != nil {
		log.Printf("asking the updater: %v", err)
	}
	writeJSON(w, http.StatusOK, v)
}

func (a *API) updateStart(w http.ResponseWriter, r *http.Request) {
	var in struct {
		To string `json:"to"`
	}
	readBody(r, &in)
	status, msg, err := a.updates().Start(r.Context(), in.To)
	if err != nil {
		log.Printf("starting the update to %q: %v", in.To, err)
	}
	if status != http.StatusAccepted {
		writeJSON(w, status, map[string]string{"error": msg})
		return
	}
	a.audit(r, "app.update_started", "version", in.To, nil)
	writeJSON(w, status, map[string]string{"to": in.To})
}
