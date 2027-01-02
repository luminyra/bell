//go:build integration

package e2e

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/luminyra/hail"
)

// logged returns the messages of bell's log at a level, with their operation or
// method.
func (e *env) logged(level string) []string {
	e.t.Helper()
	var out []string
	for line := range strings.Lines(e.log.String()) {
		var r struct {
			Level, Msg, Operation string
			Method                string `json:"rpc.method"`
		}
		if json.Unmarshal([]byte(line), &r) == nil && r.Level == level {
			out = append(out, r.Msg+" "+r.Operation+r.Method)
		}
	}
	return out
}

// TestLogLevels makes the mistakes that callers make, none of which may set off
// an alert on ERROR, and then takes a table away, which must.
func TestLogLevels(t *testing.T) {
	t.Parallel()
	e := start(t)
	admin, viewer, stranger := e.operator("root", "bell.admin"), e.operator("eve", "bell.viewer"), e.operator("mallory")
	shop := appsPath + "/shop"
	send := func(template string) map[string]any {
		return map[string]any{"recipient": map[string]string{"userId": "u"}, "template": template}
	}
	for _, x := range []struct {
		method, path, auth string
		body               any
		want               int
	}{
		// Not there.
		{"GET", "/v1/admin/notifications/none", admin, nil, 404},
		{"GET", shop + "/templates/none", admin, nil, 404},
		{"GET", shop + "/templates/none/versions", admin, nil, 404},
		{"GET", shop + "/templates/none/versions/3", admin, nil, 404},
		{"GET", appsPath + "/none", admin, nil, 404},
		{"GET", appsPath + "/none/channels", admin, nil, 404},
		{"GET", channelsPath + "NONE", admin, nil, 400},
		{"POST", shop + "/templates/none:publish", admin, map[string]any{"revision": 1}, 404},
		{"DELETE", shop + "/keys/none", admin, nil, 404},
		{"POST", "/v1/admin/deliveries/none:resend", admin, nil, 404},
		{"GET", "/v1/notifications/none", key, nil, 404},
		{"POST", "/v1/notifications", key, send("none"), 404},
		{"GET", "/v1/nowhere", key, nil, 404},
		// Wrong.
		{"POST", "/v1/notifications", key, map[string]any{"template": "order.shipped"}, 400},
		{"POST", "/v1/notifications", key, "no message", 400},
		{"PUT", "/v1/preferences", e.token("alice"), map[string]any{"timeZone": "Mars/Base"}, 400},
		{"PUT", channelsPath + "EMAIL", admin, map[string]any{"revision": 99}, 409},
		{"POST", appsPath, admin, map[string]any{"appId": "shop"}, 409},
		{"POST", appsPath, admin, map[string]any{"appId": "unheard-of"}, 400},
		{"DELETE", shop + "/keys/none", viewer, nil, 403},
		// Not allowed.
		{"GET", appsPath, stranger, nil, 403},
		{"GET", appsPath, "", nil, 401},
		{"GET", appsPath, "nonsense", nil, 401},
		{"POST", "/v1/notifications", "bk_wrong", send("order.shipped"), 401},
		{"POST", "/v1/notifications", e.token("alice"), send("order.shipped"), 403},
		{"POST", shop + "/templates", key, map[string]any{"name": "x"}, 401},
	} {
		if got := e.call(x.method, x.path, x.auth, x.body, nil); got != x.want {
			t.Errorf("%s %s: %d, want %d", x.method, x.path, got, x.want)
		}
	}
	if got := e.postText("msg_1", map[string]any{"type": "sms.code"}, hail.NewSecret()); got != http.StatusUnauthorized {
		t.Errorf("a forged text: %d", got)
	}
	if got := e.logged("ERROR"); len(got) != 0 {
		t.Errorf("logged as errors of bell's: %q", got)
	}
	info := strings.Join(e.logged("INFO"), "\n")
	for _, want := range []string{"query failed notifications.Find", "query failed templates.Get", "command failed notifications.Send", "command failed templates.Publish", "command failed settings.RevokeKey",
		"rpc call /bell.admin.v1.AdminService/GetNotification", "rpc call /bell.admin.v1.AdminService/ListApps"} {
		if !strings.Contains(info, want) {
			t.Errorf("not logged: %s", want)
		}
	}

	if _, err := e.db.ExecContext(t.Context(), "ALTER TABLE preferences RENAME TO lost"); err != nil {
		t.Fatal(err)
	}
	if got := e.call("GET", "/v1/preferences", e.token("alice"), nil, nil); got != http.StatusInternalServerError {
		t.Errorf("without the table: %d", got)
	}
	eventually(t, "the failure is an error", func() bool {
		all := strings.Join(e.logged("ERROR"), "\n")
		return strings.Contains(all, "query failed notifications.Preferences") && strings.Contains(all, "rpc call /bell.v1.InboxService/GetPreferences")
	})
}
