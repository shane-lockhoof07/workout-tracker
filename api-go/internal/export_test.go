package internal

import "net/http"

// Handlers the external tests (package internal_test, which can use the demo
// store) call without going through sign-in.

func (a *API) ChatForTest(w http.ResponseWriter, r *http.Request) { a.chat(w, r) }
func (a *API) WeekForTest(w http.ResponseWriter, r *http.Request) { a.generateWeek(w, r) }
func (a *API) FillForTest(uid int, b *TrainingBlock, weeks int) FillBlockResult {
	return a.fillBlock(uid, b, nil, weeks)
}
