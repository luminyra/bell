//go:build integration

package e2e

import (
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luminyra/bell/internal/adapter/ward/wardtest"
	"github.com/luminyra/bell/internal/bell"
	bellsdk "github.com/luminyra/bell/sdk/go"
	"github.com/luminyra/hail"
	"github.com/luminyra/seal"
	"github.com/luminyra/seal/pass"
)

const (
	appsPath     = "/v1/admin/apps"
	channelsPath = appsPath + "/shop/channels/CHANNEL_"
)

type channelJSON struct {
	Enabled                bool
	Revision               string
	Version, LatestVersion int
	Settings, SecretHints  map[string]string
	Problem                string
}

// as returns a caller of the console's API as root, who may change things.
func (e *env) as(t *testing.T) func(method, path string, body, out any, want int) {
	admin := e.operator("root", "bell.admin")
	return func(method, path string, body, out any, want int) {
		t.Helper()
		var raw map[string]any
		into := out
		if out == nil {
			into = &raw
		}
		if got := e.call(method, path, admin, body, into); got != want {
			t.Errorf("%s %s: %d, want %d: %v", method, path, got, want, raw)
		}
	}
}

// posts is an endpoint that counts the posts it gets, by the type of event.
type posts struct {
	*httptest.Server
	mu     sync.Mutex
	bodies []string
}

func startPosts(t *testing.T) *posts {
	p := &posts{}
	p.Server = httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		p.mu.Lock()
		defer p.mu.Unlock()
		p.bodies = append(p.bodies, string(b))
	}))
	t.Cleanup(p.Close)
	return p
}

func (p *posts) has(text string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.ContainsFunc(p.bodies, func(b string) bool { return strings.Contains(b, text) })
}

// TestApps adds an app of ward in the console and calls bell as it at once,
// on another replica too.
func TestApps(t *testing.T) {
	t.Parallel()
	e := start(t)
	do := e.as(t)
	for body, want := range map[string]int{"": 400, "a/b": 400, "nobody": 400, "shop": 409} {
		do("POST", appsPath, map[string]any{"appId": body}, nil, want)
	}
	type app struct {
		App struct {
			AppID, Name, DefaultLocale string
			Enabled                    bool
		}
		Revision, WardKeyHint, WardKeyProblem string
	}
	var forum app
	do("POST", appsPath, map[string]any{"appId": "forum", "defaultLocale": "zh_cn"}, &forum, 200)
	if forum.App.Name != "Forum" || forum.App.DefaultLocale != "zh-CN" || !forum.App.Enabled || forum.WardKeyHint != "" {
		t.Errorf("%+v", forum)
	}

	var made struct {
		Key    struct{ KeyID, Name, Hint, CreatedBy string }
		Secret string
	}
	do("POST", appsPath+"/forum/keys", map[string]any{"name": " "}, nil, 400)
	do("POST", appsPath+"/forum/keys", map[string]any{"name": "backend"}, &made, 200)
	if !strings.HasPrefix(made.Secret, "bk_") || made.Key.Hint != "••••"+made.Secret[len(made.Secret)-4:] || made.Key.CreatedBy != "root" {
		t.Errorf("a new key: %+v", made)
	}
	send := map[string]any{"recipient": map[string]string{"userId": "u"}, "template": "till.payment.receipt", "channels": []string{"CHANNEL_INBOX"},
		"data": map[string]string{"amount": "1", "currency": "EUR", "description": "x", "payment": "p"}}
	if code := e.call("POST", "/v1/notifications", made.Secret, send, nil); code != 200 {
		t.Fatalf("send with a new key: %d", code)
	}
	var keys struct{ Keys []map[string]any }
	do("GET", appsPath+"/forum/keys", nil, &keys, 200)
	if len(keys.Keys) != 1 || keys.Keys[0]["secret"] != nil {
		t.Errorf("keys: %v", keys)
	}

	// The other replica follows, and this one is told of what that one does.
	first := e.addrs
	e.run(e.config)
	second := e.addrs
	if code := e.call("POST", "/v1/notifications", made.Secret, send, nil); code != 200 {
		t.Errorf("on the other replica: %d", code)
	}
	do("DELETE", appsPath+"/forum/keys/"+made.Key.KeyID, nil, nil, 200)
	do("DELETE", appsPath+"/forum/keys/"+made.Key.KeyID, nil, nil, 404)
	if code := e.call("POST", "/v1/notifications", made.Secret, send, nil); code != 401 {
		t.Errorf("a revoked key: %d", code)
	}
	e.addrs = first
	eventually(t, "the revoked key is refused by the other replica", func() bool {
		return e.call("POST", "/v1/notifications", made.Secret, send, nil) == 401
	})
	e.addrs = second

	// Its settings. One who read them before another's change starts again.
	settings := map[string]any{"revision": forum.Revision, "enabled": true, "defaultLocale": "en", "categories": []map[string]any{{"name": "news"}},
		"limits": []map[string]any{{"channel": "CHANNEL_INBOX", "per": "recipient", "limit": 1, "windowSeconds": "3600"}}}
	do("PUT", appsPath+"/forum", settings, &forum, 200)
	do("PUT", appsPath+"/forum", settings, nil, 409)
	if forum.Revision == settings["revision"] {
		t.Errorf("%+v", forum)
	}
	do("PUT", appsPath+"/none", settings, nil, 404)

	do("POST", appsPath+"/forum:setWardKey", map[string]any{"key": "nope"}, nil, 400)
	do("POST", appsPath+"/forum:setWardKey", map[string]any{"key": "sk_shop"}, nil, 400)        // of another app.
	do("POST", appsPath+"/forum:setWardKey", map[string]any{"key": " sk_forum\n"}, &forum, 200) // as somebody pastes it.
	if forum.WardKeyHint != "••••" || forum.WardKeyProblem != "" {
		t.Errorf("the ward key: %+v", forum)
	}

	// Turned off, it is refused; one that was used stays.
	var shop struct{ Revision string }
	do("GET", appsPath+"/shop", nil, &shop, 200)
	do("PUT", appsPath+"/shop", map[string]any{"revision": shop.Revision, "enabled": false, "defaultLocale": "en", "categories": []map[string]any{{"name": "orders"}, {"name": "promo"}}}, nil, 200)
	if _, _, err := e.dialAs(key).Send(t.Context(), bellsdk.Message{UserID: "u", Template: "order.shipped", Data: map[string]string{"order": "1"}}); err == nil {
		t.Error("an app that is turned off sends")
	}
	do("DELETE", appsPath+"/forum", nil, nil, 400)
	do("DELETE", appsPath+"/blog", nil, nil, 200)
	do("GET", appsPath+"/blog", nil, nil, 404)
}

// TestConsoleApp has bell serve the app that operators sign in to. Its backend
// could make its users operators of every service, so none is let in: it gets no
// key of bell's, and bell holds only a key of ward's that reads.
func TestConsoleApp(t *testing.T) {
	t.Parallel()
	e := start(t)
	do := e.as(t)
	type app struct {
		App         struct{ Operators bool }
		WardKeyHint string
	}
	var made, shop app
	do("POST", appsPath, map[string]any{"appId": console}, &made, 200)
	do("GET", appsPath+"/shop", nil, &shop, 200)
	if !made.App.Operators || shop.App.Operators {
		t.Errorf("the console's app %+v, another %+v", made, shop)
	}
	path := appsPath + "/" + console
	for _, admin := range []bool{false, true} {
		do("POST", path+"/keys", map[string]any{"name": "backend", "admin": admin}, nil, 400)
	}
	// ward has the first for a key of the app, but a full one, and says of the
	// second that it does more than read.
	for _, key := range []string{"sk_" + console, "rk_full_" + console, "rk_shop"} {
		do("POST", path+":setWardKey", map[string]any{"key": key}, nil, 400)
	}
	do("POST", path+":setWardKey", map[string]any{"key": "rk_" + console}, &made, 200)
	if made.WardKeyHint == "" {
		t.Error("the ward key was not set")
	}
	// Another app may have either.
	do("POST", appsPath+"/shop:setWardKey", map[string]any{"key": "rk_shop"}, nil, 200)

	// What is in the database from before, or written into it, is not used.
	if _, err := e.db.ExecContext(t.Context(), "UPDATE app_keys SET app_id = $1 WHERE app_id = 'blog'", console); err != nil {
		t.Fatal(err)
	}
	do("POST", path+":setWardKey", map[string]any{"key": "rk_" + console}, nil, 200) // has the settings read again.
	send := map[string]any{"recipient": map[string]string{"userId": "root"}, "template": "till.payment.receipt",
		"data": map[string]string{"amount": "1", "currency": "EUR", "description": "x", "payment": "p"}}
	for _, key := range []string{"bk_blogblogblogblogblogblogblogblogblog", "bk_adminadminadminadminadminadminblog"} {
		if code := e.call("POST", "/v1/notifications", key, send, nil); code != 401 {
			t.Errorf("a key of the console's app: %d", code)
		}
	}
	// Operators read theirs in the console alone, each their own.
	root := e.operator("root", "bell.admin")
	if code := e.call("GET", "/v1/inbox", root, nil, nil); code != 401 && code != 403 {
		t.Errorf("an operator's token at InboxService: %d", code)
	}
	if code := e.call("GET", "/v1/admin/inbox", e.token("alice"), nil, nil); code != 401 {
		t.Errorf("a user's token at the console's inbox: %d", code)
	}
}

// dialAs is a client of the replica in use.
func (e *env) dialAs(key string) *bellsdk.Client {
	e.t.Helper()
	c, err := bellsdk.Dial(bellsdk.ClientConfig{Address: e.addrs["grpc"].String(), Key: key, Insecure: true})
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = c.Close() })
	return c
}

// TestChannels changes the channels of a running bell.
func TestChannels(t *testing.T) {
	t.Parallel()
	e := start(t)
	do := e.as(t)
	ctx := t.Context()
	e.user("alice", wardtest.User{Email: "alice@example.com", EmailVerified: true})
	sale := func(who string) string {
		t.Helper()
		e.user(who, wardtest.User{})
		n, _, err := e.client.Send(ctx, bellsdk.Message{UserID: who, Template: "promo.sale", Data: map[string]string{"item": "everything for " + who}})
		if err != nil {
			t.Fatal(err)
		}
		return n.GetId()
	}

	// The webhook moves to another endpoint, without a restart.
	var hook, moved channelJSON
	do("GET", channelsPath+"WEBHOOK", nil, &hook, 200)
	if !hook.Enabled || hook.Version != 1 || hook.Settings["events"] != "inbox.*, delivery.*" || !strings.HasPrefix(hook.SecretHints["url"], "http://127.0.0.1:") || len(hook.SecretHints) != 2 {
		t.Errorf("imported: %+v", hook)
	}
	there, secret := startPosts(t), hail.NewSecret().Encode()
	change := map[string]any{"revision": hook.Revision, "enabled": true, "secrets": map[string]string{"url": there.URL + "/hidden-path-of-ours", "secret": secret}}
	do("PUT", channelsPath+"WEBHOOK", change, &moved, 200)
	do("PUT", channelsPath+"WEBHOOK", change, nil, 409)
	if moved.Version != 2 || moved.Revision == hook.Revision || len(moved.Settings) != 0 || !strings.HasSuffix(moved.SecretHints["url"], "ours") {
		t.Errorf("saved: %+v", moved)
	}
	sale("bob")
	eventually(t, "the new endpoint", func() bool { return there.has("everything for bob") })

	// Back to the version before, and forth.
	do("POST", channelsPath+"WEBHOOK:rollback", map[string]any{"version": 1}, &moved, 200)
	if moved.Version != 1 || moved.LatestVersion != 2 {
		t.Errorf("rolled back: %+v", moved)
	}
	sale("carol")
	e.hook.wait(t, "notification promo.sale Sale Half off everything for carol")
	do("POST", channelsPath+"WEBHOOK:rollback", map[string]any{"version": 9}, nil, 404)
	var versions struct {
		Versions []struct {
			Version   int
			Live      bool
			CreatedBy string
		}
	}
	do("GET", channelsPath+"WEBHOOK/versions", nil, &versions, 200)
	if v := versions.Versions; len(v) != 2 || v[0].Live || !v[1].Live || v[0].CreatedBy != "root" || v[1].CreatedBy != "import" {
		t.Errorf("versions: %+v", v)
	}

	// Turned off, nothing goes through it, and Send does not take it.
	do("POST", channelsPath+"WEBHOOK:disable", nil, &moved, 200)
	if got := states(e.settled(sale("dave"))); len(got) != 1 || !strings.HasPrefix(got[0], "webhook skipped") {
		t.Errorf("turned off: %q", got)
	}
	do("POST", channelsPath+"WEBHOOK:enable", nil, &moved, 200)
	do("DELETE", channelsPath+"WECHAT", nil, nil, 200)
	do("GET", channelsPath+"WECHAT", nil, nil, 404)
	do("DELETE", channelsPath+"WECHAT", nil, nil, 404)

	// A mail server: the password stays while the server does, and goes to no
	// other one.
	var mail channelJSON
	do("GET", channelsPath+"EMAIL", nil, &mail, 200)
	save := func(settings map[string]string, keep ...string) map[string]any {
		return map[string]any{"revision": mail.Revision, "enabled": true, "settings": settings, "keepSecrets": keep}
	}
	server := map[string]string{"addr": "smtp.shop.example:587", "username": "shop", "from": "New Shop <no-reply@shop.example>"}
	do("PUT", channelsPath+"EMAIL", save(map[string]string{"addr": "smtp.evil.example:587", "username": "shop", "from": "a@shop.example"}, "password"), nil, 400)
	do("PUT", channelsPath+"EMAIL", save(server, "password"), &mail, 200)
	if mail.Version != 2 || mail.SecretHints["password"] != "••••" {
		t.Errorf("mail: %+v", mail)
	}
	var feishu channelJSON
	do("GET", channelsPath+"FEISHU", nil, &feishu, 200)
	for name, c := range map[string]struct {
		channel string
		body    map[string]any
	}{
		"an internal mail server": {"EMAIL", save(map[string]string{"addr": "10.0.0.5:25", "security": "none", "from": "a@shop.example"})},
		"a link-local endpoint":   {"WEBHOOK", map[string]any{"revision": moved.Revision, "enabled": true, "secrets": map[string]string{"url": "http://169.254.169.254/latest", "secret": secret}}},
		"an IPv6 one":             {"WEBHOOK", map[string]any{"revision": moved.Revision, "enabled": true, "secrets": map[string]string{"url": "http://[fd00::1]/", "secret": secret}}},
		"an unknown setting":      {"EMAIL", save(map[string]string{"addr": "smtp.shop.example:587", "from": "a@shop.example", "x": "y"})},
		"a secret in the open":    {"EMAIL", save(map[string]string{"addr": "smtp.shop.example:587", "from": "a@shop.example", "password": "in-the-open"})},
		"incomplete":              {"EMAIL", save(map[string]string{"addr": "smtp.shop.example:587"})},
		"no robot of a platform":  {"FEISHU", map[string]any{"revision": feishu.Revision, "secrets": map[string]string{"groups.ops.url": "http://example.com/robot"}}},
	} {
		t.Run(name, func(t *testing.T) { e.as(t)("PUT", channelsPath+c.channel, c.body, nil, 400) })
	}
	do("PUT", channelsPath+"99", save(server), nil, 400)

	// Tests, also of a channel that is off, go through what is saved.
	do("POST", channelsPath+"EMAIL:disable", nil, nil, 200)
	try := func(channel, id, address string, want string) {
		t.Helper()
		var o struct{ State, Error string }
		do("POST", channelsPath+channel+":test", map[string]any{"requestId": id, "address": address}, &o, 200)
		if o.State != "TEST_STATE_"+want {
			t.Errorf("test of %s: %+v", channel, o)
		}
	}
	try("EMAIL", "m-1", "me@example.com", "SENT")
	try("EMAIL", "m-1", "me@example.com", "SENT") // asked again, not sent again.
	if m := e.mail.next(t); m.To != "me@example.com" || !strings.Contains(m.Subject, "Shop") {
		t.Errorf("test mail: %+v", m)
	}
	e.mail.none(t)
	try("SMS", "s-1", "+8613900139000", "SENT")
	try("INBOX", "i-1", "alice", "SENT")
	try("WECOM", "c-1", "group:ops", "SENT")
	do("POST", channelsPath+"WEBHOOK:rollback", map[string]any{"version": 2}, nil, 200)
	try("WEBHOOK", "w-1", "", "SENT")
	if !there.has(`"type":"test"`) {
		t.Error("no test event")
	}
	there.Close()
	try("WEBHOOK", "w-2", "", "FAILED")
	do("POST", channelsPath+"SMS:test", map[string]any{"requestId": "s-2", "address": "+4915112345678"}, nil, 400)
	do("POST", channelsPath+"WECHAT:test", map[string]any{"requestId": "x"}, nil, 404)

	e.noSecrets(t, "hidden-path-of-ours", secret, "smtp-secret", "twilio-secret", "topsecret", "wecom-secret", "wns-secret", secretKey, "in-the-open")
}

// noSecrets checks that the database, the log and the API show none of
// secrets.
func (e *env) noSecrets(t *testing.T, secrets ...string) {
	t.Helper()
	viewer := e.operator("eve", "bell.viewer")
	all := map[string]string{"log": e.log.String(), "import": e.told}
	read := func(name, path string) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+e.addrs["http"].String()+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+viewer)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK || len(b) < 3 {
			t.Errorf("%s: %d %s", path, resp.StatusCode, b)
		}
		all[name] = string(b)
	}
	read("app", appsPath+"/shop")
	read("keys", appsPath+"/shop/keys")
	read("status", appsPath+"/shop/channels")
	read("audit", "/v1/admin/audit?pageSize=100")
	for _, c := range []string{"EMAIL", "SMS", "PUSH", "WEBHOOK", "WECOM", "DINGTALK", "FEISHU"} {
		read(c, channelsPath+c)
		read(c+" versions", channelsPath+c+"/versions")
	}
	for _, table := range []string{"apps", "app_keys", "channels", "channel_versions", "bell_audit"} {
		rows, err := e.db.QueryContext(t.Context(), "SELECT x::text FROM "+table+" x")
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var row string
			if err := rows.Scan(&row); err != nil {
				t.Fatal(err)
			}
			all["table "+table] += row
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
	}
	for where, text := range all {
		for _, s := range append(secrets, key, adminKey, masterKey) {
			if strings.Contains(text, s) {
				t.Errorf("%s holds %q", where, s)
			}
		}
	}
}

// TestBadSettings checks that what is wrong in the database stops nothing that
// worked, on a running bell, and that a new master key takes over.
func TestBadSettings(t *testing.T) {
	t.Parallel()
	e := start(t)
	do := e.as(t)
	ctx := t.Context()
	e.user("alice", wardtest.User{Email: "alice@example.com", EmailVerified: true})
	exec := func(query string) {
		t.Helper()
		if _, err := e.db.ExecContext(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	mail := func() {
		t.Helper()
		if _, _, err := e.client.Send(ctx, bellsdk.Message{UserID: "alice", Template: "order.shipped", Channels: []bellsdk.Channel{bellsdk.ChannelEmail}, Data: map[string]string{"order": "1"}}); err != nil {
			t.Fatal(err)
		}
		if m := e.mail.next(t); m.To != "alice@example.com" {
			t.Errorf("%+v", m)
		}
	}
	mail()
	// Sealed with another key, as after a restore of another database.
	exec(`UPDATE channel_versions SET secrets = 'benc1:9:AAAA', created_at = now() WHERE channel = 'email' AND app_id = 'shop'`)
	exec(`UPDATE settings_revision SET revision = revision + 1`)
	var broken channelJSON
	eventually(t, "the problem", func() bool {
		do("GET", channelsPath+"EMAIL", nil, &broken, 200)
		return broken.Problem != ""
	})
	mail()
	// The settings cannot be read at all.
	exec(`ALTER TABLE apps RENAME TO apps_gone`)
	exec(`UPDATE settings_revision SET revision = revision + 1`)
	eventually(t, "a failure to read", func() bool { return strings.Contains(e.log.String(), "the settings cannot be read") })
	mail()
	do("GET", appsPath, nil, nil, 500)
	exec(`ALTER TABLE apps_gone RENAME TO apps`)
	eventually(t, "the settings again", func() bool { return strings.Contains(e.log.String(), "the settings can be read again") })

	do("PUT", channelsPath+"EMAIL", map[string]any{"revision": broken.Revision, "enabled": true, "keepSecrets": []string{"password"},
		"settings": map[string]string{"addr": "smtp.shop.example:587", "from": "a@shop.example"}}, nil, 400)
	do("PUT", channelsPath+"EMAIL", map[string]any{"revision": broken.Revision, "enabled": true, "secrets": map[string]string{"password": "a-new-password"},
		"settings": map[string]string{"addr": "smtp.shop.example:587", "username": "shop", "from": "a@shop.example"}}, &broken, 200)
	if broken.Problem != "" {
		t.Errorf("repaired: %+v", broken)
	}
	mail()

	// A new master key: everything is sealed with it at the start.
	raw, err := os.ReadFile(e.config)
	if err != nil {
		t.Fatal(err)
	}
	next := "ZmVkY2JhOTg3NjU0MzIxMGZlZGNiYTk4NzY1NDMyMTA="
	path := filepath.Join(t.TempDir(), "bell.toml")
	text := strings.Replace(string(raw), `key = "`+masterKey+`"`, `key = "`+next+`"`+"\nkey_id = \"2\"\nprevious = { \"1\" = \""+masterKey+`" }`, 1)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	e.run(path)
	if n := e.count("channel_versions WHERE secrets LIKE 'benc1:1:%'") + e.count("apps WHERE ward_key LIKE 'benc1:1:%'"); n != 0 {
		t.Errorf("%d still sealed with the key before", n)
	}
	// One was sealed with a key that nobody has, and is no longer live.
	if n := e.count("channel_versions WHERE secrets LIKE 'benc1:9:%'"); n != 1 || !strings.Contains(e.log.String(), "stored secrets cannot be opened") {
		t.Errorf("lost: %d", n)
	}
	mail()
	e.noSecrets(t, next, "a-new-password")
}

// TestSettingsAtStart checks that bell starts with settings it cannot use, and serves
// what it can.
func TestSettingsAtStart(t *testing.T) {
	t.Parallel()
	e := start(t)
	// An import is done once.
	for _, args := range [][]string{{e.old, "-config", e.config}, {e.old, "-yes", "-config", e.config}} {
		var out strings.Builder
		if err := bell.Import(t.Context(), args, bell.Options{Log: e.log, Lookup: noEnv}, &out); err == nil || !strings.Contains(err.Error(), "already") {
			t.Errorf("imported again: %v", err)
		}
	}
	if _, err := e.db.ExecContext(t.Context(), `UPDATE channel_versions SET secrets = 'benc1:1:AAAA' WHERE channel = 'email' AND app_id = 'shop'`); err != nil {
		t.Fatal(err)
	}
	e.run(e.config)
	e.user("bob", wardtest.User{})
	c := e.dialAs(key)
	n, _, err := c.Send(t.Context(), bellsdk.Message{UserID: "bob", Template: "order.shipped", Channels: []bellsdk.Channel{bellsdk.ChannelInbox}, Data: map[string]string{"order": "1"}})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the inbox item", func() bool { return e.count("inbox_items WHERE notification_id = $1", n.GetId()) == 1 })
	var status struct {
		Channels []struct{ Channel, Setup, Problem string }
	}
	e.as(t)("GET", appsPath+"/shop/channels", nil, &status, 200)
	if status.Channels[0].Problem == "" || status.Channels[1].Problem != "" {
		t.Errorf("%+v", status.Channels[:2])
	}
}

// TestUnreadableRows checks that a row which bell cannot read, such as after a
// change by hand, holds back nothing but itself: neither a change of another
// app, nor the start.
func TestUnreadableRows(t *testing.T) {
	t.Parallel()
	e := start(t)
	do, ctx := e.as(t), t.Context()
	exec := func(query string) {
		t.Helper()
		if _, err := e.db.ExecContext(ctx, query); err != nil {
			t.Fatal(err)
		}
		if _, err := e.db.ExecContext(ctx, `UPDATE settings_revision SET revision = revision + 1`); err != nil {
			t.Fatal(err)
		}
	}
	type app struct {
		AppID, DefaultLocale, Problem string
		Enabled, Stopped              bool
	}
	blog := func() app {
		t.Helper()
		var list struct{ Apps []app }
		do("GET", appsPath, nil, &list, 200)
		for _, a := range list.Apps {
			if a.AppID == "blog" {
				return a
			}
		}
		t.Fatalf("no blog: %+v", list)
		return app{}
	}
	exec(`UPDATE apps SET settings = '{"default_locale": 5}' WHERE app_id = 'blog'`)
	exec(`UPDATE channel_versions SET settings = '[]' WHERE app_id = 'shop' AND channel = 'email'`)
	eventually(t, "the problems", func() bool {
		return blog().Problem != "" && strings.Contains(e.log.String(), "the settings of an app cannot be used")
	})
	if a := blog(); a.Stopped || a.DefaultLocale != "en" {
		t.Errorf("those from before: %+v", a)
	}
	var mail channelJSON
	do("GET", channelsPath+"EMAIL", nil, &mail, 200)
	if mail.Problem == "" {
		t.Errorf("%+v", mail)
	}
	// Another app's change holds at once.
	do("POST", channelsPath+"WEBHOOK:disable", nil, nil, 200)
	n, _, err := e.client.Send(ctx, bellsdk.Message{UserID: "alice", Template: "team.alert", Channels: []bellsdk.Channel{bellsdk.ChannelWebhook}, Data: map[string]string{"text": "x"}})
	if err == nil {
		eventually(t, "the delivery", func() bool {
			return e.count("deliveries WHERE notification_id = $1 AND state = 'skipped' AND reason = 'not_configured'", n.GetId()) == 1
		})
	}

	// It starts, and stops only what it cannot read.
	e.run(e.config)
	if a := blog(); a.Problem == "" || !a.Stopped {
		t.Errorf("after a start: %+v", a)
	}
	e.user("bob", wardtest.User{})
	if _, _, err := e.dialAs(key).Send(ctx, bellsdk.Message{UserID: "bob", Template: "order.shipped", Channels: []bellsdk.Channel{bellsdk.ChannelInbox}, Data: map[string]string{"order": "1"}}); err != nil {
		t.Errorf("the other app: %v", err)
	}
	var made struct{ Secret string }
	do("POST", appsPath+"/blog/keys", map[string]any{"name": "x"}, &made, 200)
	send := map[string]any{"recipient": map[string]string{"userId": "u"}, "template": "till.payment.receipt", "channels": []string{"CHANNEL_INBOX"},
		"data": map[string]string{"amount": "1", "currency": "EUR", "description": "x", "payment": "p"}}
	if code := e.call("POST", "/v1/notifications", made.Secret, send, nil); code != http.StatusServiceUnavailable {
		t.Errorf("the app that cannot be read: %d", code)
	}
	// What cannot be read is repaired with a save, of the inbox too, which has
	// nothing to save.
	exec(`UPDATE channel_versions SET settings = '[]' WHERE app_id = 'blog' AND channel = 'inbox'`)
	var inbox channelJSON
	do("GET", appsPath+"/blog/channels/CHANNEL_INBOX", nil, &inbox, 200)
	do("PUT", appsPath+"/blog/channels/CHANNEL_INBOX", map[string]any{"revision": inbox.Revision, "enabled": true}, &inbox, 200)
	if inbox.Version != 2 || inbox.Problem != "" {
		t.Errorf("the inbox: %+v", inbox)
	}
	var settings struct{ Revision string }
	do("GET", appsPath+"/blog", nil, &settings, 200)
	do("POST", appsPath+"/blog:setWardKey", map[string]any{"key": ""}, nil, 400)
	do("PUT", appsPath+"/blog", map[string]any{"revision": settings.Revision, "enabled": true, "defaultLocale": "en"}, nil, 200)
	if a := blog(); a.Problem != "" || a.Stopped {
		t.Errorf("repaired: %+v", a)
	}
	if code := e.call("POST", "/v1/notifications", made.Secret, send, nil); code != http.StatusOK {
		t.Errorf("repaired: %d", code)
	}
}

// TestSecretsStayPut checks that who can write to the database, but has not
// the key, cannot have a channel's secrets sent to a server of theirs.
func TestSecretsStayPut(t *testing.T) {
	t.Parallel()
	e := start(t)
	do, ctx := e.as(t), t.Context()
	there := startPosts(t)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := e.db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
		if _, err := e.db.ExecContext(ctx, `UPDATE settings_revision SET revision = revision + 1`); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE channel_versions SET settings = jsonb_set(settings, '{endpoint}', to_jsonb($1::text)), created_at = now() WHERE app_id = 'shop' AND channel = 'wecom'`, there.URL)
	eventually(t, "the problem", func() bool {
		var c channelJSON
		do("GET", channelsPath+"WECOM", nil, &c, 200)
		return c.Problem != ""
	})
	do("POST", channelsPath+"WECOM:test", map[string]any{"requestId": "c-1", "address": "someone"}, nil, 400)
	if len(there.bodies) != 0 {
		t.Errorf("called: %v", there.bodies)
	}

	// A channel that is deleted and set up again is another one: a page from
	// before cannot save over it, and its secrets do not open in it.
	var first, again channelJSON
	do("GET", channelsPath+"EMAIL", nil, &first, 200)
	var sealed string
	if err := e.db.QueryRowContext(ctx, `SELECT secrets FROM channel_versions WHERE app_id = 'shop' AND channel = 'email' AND version = 1`).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	do("DELETE", channelsPath+"EMAIL", nil, nil, 200)
	mail := func(revision string) map[string]any {
		return map[string]any{"revision": revision, "enabled": true, "settings": first.Settings, "secrets": map[string]string{"password": "another-password"}}
	}
	do("PUT", channelsPath+"EMAIL", mail("0"), &again, 200)
	do("PUT", channelsPath+"EMAIL", mail(first.Revision), nil, 409)
	if again.Version != 1 || again.Revision == first.Revision {
		t.Errorf("set up again: %+v", again)
	}
	exec(`UPDATE channel_versions SET secrets = $1 WHERE app_id = 'shop' AND channel = 'email'`, sealed)
	eventually(t, "the problem", func() bool {
		var c channelJSON
		do("GET", channelsPath+"EMAIL", nil, &c, 200)
		return c.Problem != ""
	})
}

// TestAppsWithoutWard has ward gone while an app is turned on: whoever has a
// token goes on, and only those of an app that is off are refused.
func TestAppsWithoutWard(t *testing.T) {
	t.Parallel()
	e := start(t)
	do := e.as(t)
	token := func(app string) string {
		tok, err := e.signer.Sign(t.Context(), seal.Token{Subject: "alice", Audience: []string{app}, TTL: time.Hour, Extra: map[string]any{"sid": "s-1"}})
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	inbox := func(app string) string {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+e.addrs["http"].String()+"/v1/inbox", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token(app))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		body, _ := io.ReadAll(resp.Body)
		return strconv.Itoa(resp.StatusCode) + " " + string(body)
	}
	turn := func(app string, on bool) {
		t.Helper()
		var now struct{ Revision string }
		do("GET", appsPath+"/"+app, nil, &now, 200)
		do("PUT", appsPath+"/"+app, map[string]any{"revision": now.Revision, "enabled": on, "defaultLocale": "en", "categories": []map[string]any{{"name": "orders"}, {"name": "promo"}}}, nil, 200)
	}
	in := func(app string) {
		t.Helper()
		if got := inbox(app); !strings.HasPrefix(got, "200 ") {
			t.Errorf("a user of %s: %s", app, got)
		}
	}
	turn("blog", false)
	in("shop")
	if got := inbox("blog"); !strings.HasPrefix(got, "401 ") {
		t.Errorf("a user of an app that has been off: %s", got)
	}
	do("GET", appsPath, nil, nil, 200) // ward's keys are known to the console too.

	e.http.Close()
	turn("blog", true)
	in("shop")
	in("blog")
	turn("shop", false)
	in("blog")
	if got := inbox("shop"); !strings.HasPrefix(got, "403 ") || !strings.Contains(got, "BELL_UNKNOWN_APP") {
		t.Errorf("a user of an app that is off: %s", got)
	}
	if !strings.Contains(e.log.String(), `"level":"INFO","msg":"refused a user of an app that is not served","app":"shop"`) {
		t.Error("the log does not tell of it")
	}
	// Nor are operators users of an app, whatever is on.
	if got := inbox(console); !strings.HasPrefix(got, "401 ") {
		t.Errorf("an operator: %s", got)
	}
	turn("shop", true)
	in("shop")
}

// TestBehindGateway has a gateway pass on who a user is, without their token.
func TestBehindGateway(t *testing.T) {
	t.Parallel()
	e := start(t)
	inbox := func(secret, app string) int {
		t.Helper()
		key, err := base64.StdEncoding.DecodeString(secret)
		if err != nil {
			t.Fatal(err)
		}
		gateway, err := pass.NewSigner(pass.SignerConfig{Secret: key})
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+e.addrs["http"].String()+"/v1/inbox", nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := gateway.Write(pass.HeaderCarrier(req.Header), pass.Identity{Issuer: issuer, Subject: "alice", App: app}); err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if code := inbox(gatewaySecret, appID); code != http.StatusOK {
		t.Errorf("a user whom the gateway knows: %d", code)
	}
	if code := inbox(base64.StdEncoding.EncodeToString(make([]byte, 32)), appID); code != http.StatusUnauthorized {
		t.Errorf("signed with another secret: %d", code)
	}
	if code := inbox(gatewaySecret, console); code != http.StatusUnauthorized {
		t.Errorf("an operator: %d", code)
	}
}
