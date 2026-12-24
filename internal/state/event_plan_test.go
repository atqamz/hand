package state

import (
	"strings"
	"testing"
)

func TestEventQueriesUseAnIndex(t *testing.T) {
	s, _ := openTest(t)
	const (
		byTask     = "SEARCH event USING INDEX event_task (task_id=?"
		byKindTask = "USING INDEX event_kind_task (kind=? AND task_id=?"
		byCursor   = "SEARCH event USING INTEGER PRIMARY KEY (rowid>?)"
	)
	for name, c := range map[string]struct{ query, want string }{
		"task events":    {taskEventsQuery, byTask},
		"attempt events": {attemptEventsQuery, byTask},
		"attempt before": {attemptBeforeQuery, byTask},
		"turn start":     {turnStartQuery, byTask},
		"context marks":  {contextMarksQuery, byKindTask},
		"capped":         {cappedQuery, byKindTask},
		"model note":     {modelNoteQuery, byKindTask},
		"quiet report":   {quietReportQuery, byKindTask},
		"pending hand":   {pendingHandQuery, byKindTask},
		"undelivered":    {undeliveredQuery, byKindTask},
		"turn ends":      {turnEndsQuery, byKindTask},
		"touched count":  {touchedCountQuery, byCursor},
		"touched":        {touchedQuery, byCursor},
	} {
		args := make([]any, strings.Count(c.query, "?"))
		for i := range args {
			args[i] = 1
		}
		searches := 0
		for _, d := range queryPlan(t, s, c.query, args...) {
			if !strings.Contains(d+" ", " event ") {
				continue
			}
			searches++
			if !strings.Contains(d, c.want) {
				t.Errorf("%s: plan step %q, want %q", name, d, c.want)
			}
		}
		if searches == 0 {
			t.Errorf("%s: no plan step reads event", name)
		}
	}
}
