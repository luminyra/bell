//go:build integration

package e2e

import (
	"strings"
	"testing"
	"time"
)

// Apps with IDs as ward makes them: it deleted one, and has the other.
const (
	lostApp = "0198c0de-0000-7000-8000-000000000001"
	keptApp = "0198c0de-0000-7000-8000-000000000002"
)

// An app that ward deleted while bell did not hear of it goes all the same, for the
// same reason in the audit, and so does what a removal that was cut short left.
// Nothing goes that ward has, or while ward does not answer.
func TestSweep(t *testing.T) {
	t.Parallel()
	e := start(t)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := e.db.ExecContext(t.Context(), query, args...); err != nil {
			t.Fatal(err)
		}
	}
	for _, app := range []string{lostApp, keptApp} {
		exec("INSERT INTO apps SELECT (jsonb_populate_record(a, jsonb_build_object('app_id', $1::text))).* FROM apps a WHERE app_id = $2", app, "blog")
		exec("INSERT INTO preferences (app_id, user_id, updated_at) VALUES ($1, 'ada', now())", app)
	}
	of := func(app string) int {
		t.Helper()
		return e.count("apps WHERE app_id = $1", app) + e.count("preferences WHERE app_id = $1", app)
	}
	e.sweep = 10 * time.Millisecond
	e.run(e.config)
	eventually(t, "the deleted app to go", func() bool { return of(lostApp) == 0 })
	if n := of(keptApp); n != 2 || e.count("apps WHERE app_id = $1", "blog") != 1 {
		t.Errorf("an app that ward has: %d rows are left", n)
	}
	if n := e.count("bell_audit WHERE stream = $1 AND action = 'app.delete' AND actor_id = 'ward'", lostApp); n != 1 {
		t.Errorf("%d records of it", n)
	}

	eventually(t, "the removal to end", func() bool {
		return strings.Contains(e.log.String(), "removed what was kept of an app that ward deleted")
	})
	// As when a removal ended with the process, after the app and before all else.
	exec("INSERT INTO preferences (app_id, user_id, updated_at) VALUES ($1, 'ada', now())", lostApp)
	e.run(e.config)
	eventually(t, "the rest of the deleted app to go", func() bool { return of(lostApp) == 0 })
}
