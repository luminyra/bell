//go:build integration

package e2e

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	bellv1 "github.com/luminyra/bell/api/gen/go/bell/v1"
	"github.com/luminyra/bell/internal/adapter/ward/wardtest"
	"github.com/luminyra/bell/internal/bell"
	bellsdk "github.com/luminyra/bell/sdk"
	"github.com/luminyra/ward/sdk/leavers"
)

// TestDeleteUsers has ward delete users without bell hearing of it, and an
// operator find them while bell runs.
func TestDeleteUsers(t *testing.T) {
	id := func(n int) string { return fmt.Sprintf("0193c3b0-0000-7000-8000-%012d", n) }
	here, gone, muted, stranger := id(1), id(2), id(3), id(9)
	agent := "machine_" + id(4)

	var empty atomic.Bool

	// ward's HTTP side: a key is of one app, and only one user is there.
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth2/revoke", func(w http.ResponseWriter, r *http.Request) {
		if r.PostFormValue("client_id") != appID || r.PostFormValue("client_secret") != secretKey {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"invalid_client"}`))
		}
	})
	mux.HandleFunc("GET /v1/{kind}/{id}", func(w http.ResponseWriter, r *http.Request) {
		reason := map[string]string{"users": "USER_NOT_FOUND", "machines": "MACHINE_NOT_FOUND"}[r.PathValue("kind")]
		if r.PathValue("id") != here || empty.Load() {
			w.WriteHeader(http.StatusNotFound)
			_, _ = fmt.Fprintf(w, `{"details":[{"reason":%q,"domain":"ward.luminyra.dev"}]}`, reason)
		}
	})
	ward := httptest.NewServer(mux)
	t.Cleanup(ward.Close)

	e := start(t)
	ctx := t.Context()
	for _, u := range []string{here, gone, agent, "old-name"} {
		e.user(u, wardtest.User{})
		if _, _, err := e.client.Send(ctx, bellsdk.Message{UserID: u, Template: "order.shipped", Data: map[string]string{"order": u}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.db.ExecContext(ctx, `INSERT INTO preferences (app_id, user_id, updated_at) VALUES ('shop', $1, now()), ('blog', $1, now())`, muted); err != nil {
		t.Fatal(err)
	}
	eventually(t, "all delivered", func() bool {
		return e.count("inbox_items") == 4 && e.count("deliveries WHERE state = 'pending'") == 0 && e.count("bell_webhooks") == 0
	})

	raw, err := os.ReadFile(e.config)
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(t.TempDir(), "bell.toml")
	text := regexp.MustCompile(`(?m)^jwks_url = .*$`).ReplaceAllString(string(raw), `jwks_url = "`+ward.URL+`/.well-known/jwks.json"`)
	if err := os.WriteFile(config, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (string, error) {
		var out strings.Builder
		err := bell.DeleteUsers(ctx, append(append([]string{appID}, args...), "-config", config), bell.Options{
			Log: e.log, Lookup: func(string) (string, bool) { return "", false },
		}, &out)
		return out.String(), err
	}
	has := func(out string, err error, lines ...string) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range lines {
			if !regexp.MustCompile(`(?m)^` + l + `$`).MatchString(out) {
				t.Errorf("no line %s in\n%s", l, out)
			}
		}
	}

	out, err := run()
	has(out, err, gone+`  deleted at ward.*, would delete 1 notification, 1 inbox item(, \d+ events?)?`, muted+"  deleted at ward.*, would delete 1 set of preferences",
		agent+"  deleted at ward.*, would delete 1 notification, 1 inbox item.*", `Total: 3 to delete, 1 still at ward, 1 not IDs of ward's\. .*-yes.*`)
	if n := e.count("deleted_users"); n != 0 || e.count("inbox_items") != 4 {
		t.Fatalf("looking changed something: %d users deleted", n)
	}

	out, err = run(stranger, here, gone, "-yes")
	has(out, err, stranger+"  no record of it.*", here+"  is still at ward.*", gone+"  deleted at ward.*, deleted 1 notification, 1 inbox item.*", `Total: 1 deleted, 1 still at ward, 1 without a record\.`)
	e.deleted(gone)
	if e.count("deleted_users") != 1 || e.count("notifications WHERE user_id = $1", gone) != 0 || e.count("inbox_items") != 3 {
		t.Error("more, or less, was deleted than named")
	}

	// Who was handled is not listed again, whatever is left of them.
	if _, err := e.db.ExecContext(ctx, `INSERT INTO preferences (app_id, user_id, updated_at) VALUES ('shop', $1, now())`, gone); err != nil {
		t.Fatal(err)
	}
	out, err = run("-yes")
	has(out, err, muted+"  deleted at ward.*, deleted 1 set of preferences", `Total: 2 deleted, 1 still at ward, 1 not IDs of ward's\.`)
	if strings.Contains(out, gone) || e.count("preferences WHERE app_id = 'blog'") != 1 || e.count("inbox_items") != 2 {
		t.Errorf("another app's, or handled before:\n%s", out)
	}

	// Their address, which the operator knows, and not that of another.
	for _, address := range []string{"gone@example.com", "here@example.com"} {
		if _, _, err := e.client.Send(ctx, bellsdk.Message{Email: address, Template: "order.shipped", Channels: []bellv1.Channel{bellv1.Channel_CHANNEL_EMAIL}, Data: map[string]string{"order": "A"}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.db.ExecContext(ctx, "DELETE FROM preferences WHERE app_id = 'shop' AND user_id = $1", gone); err != nil {
		t.Fatal(err)
	}
	out, err = run(gone, "-yes")
	has(out, err, gone+"  no record of it.*")
	out, err = run(gone, "-email", "Gone@example.com", "-phone=+15550007777")
	has(out, err, gone+"  deleted at ward.*, would delete 1 notification.*")
	out, err = run(gone, "-email", "Gone@example.com", "-yes")
	has(out, err, gone+"  deleted at ward.*, deleted 1 notification.*")
	if e.count("notifications WHERE email = 'gone@example.com'") != 0 || e.count("notifications WHERE email = 'here@example.com'") != 1 {
		t.Error("the wrong address, or none, was cleared")
	}

	// Ward runs on a backup: who registered after it is not deleted.
	late := "0193c3b1-0000-7000-8000-000000000005"
	if _, err := e.db.ExecContext(ctx, `INSERT INTO preferences (app_id, user_id, updated_at) VALUES ('shop', $1, now())`, late); err != nil {
		t.Fatal(err)
	}
	if out, err := run("-yes"); !errors.Is(err, leavers.ErrOldWard) || !strings.Contains(out, late) || e.count("preferences WHERE user_id = $1", late) != 1 {
		t.Errorf("%v:\n%s", err, out)
	}

	// A ward that knows nobody of the app is not trusted.
	empty.Store(true)
	before := e.count("inbox_items")
	if out, err := run(id(1), "-yes"); !errors.Is(err, leavers.ErrNobody) || e.count("inbox_items") != before {
		t.Errorf("%v:\n%s", err, out)
	}
	ward.Close()
	if _, err := run("-yes"); !errors.Is(err, leavers.ErrUnsettled) || strings.Contains(err.Error(), secretKey) {
		t.Error(err)
	}
}
