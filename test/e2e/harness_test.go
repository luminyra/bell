//go:build integration

// Package e2e runs bell against PostgreSQL, an embedded NATS server and a
// fake ward, with fake email, SMS and push providers: backends call it with
// the SDK, users over HTTP with ward's tokens, and ward posts its texts.
package e2e

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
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

	"github.com/luminyra/beam"
	bellv1 "github.com/luminyra/bell/api/gen/go/bell/v1"
	"github.com/luminyra/bell/event"
	"github.com/luminyra/bell/internal/adapter/providers"
	"github.com/luminyra/bell/internal/adapter/ward/wardtest"
	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/bell"
	"github.com/luminyra/bell/internal/domain/notify"
	bellsdk "github.com/luminyra/bell/sdk/go"
	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/dove/smtp"
	"github.com/luminyra/hail"
	"github.com/luminyra/resil"
	"github.com/luminyra/seal"
	"github.com/nats-io/nats-server/v2/server"
	natsgo "github.com/nats-io/nats.go"
)

const (
	issuer    = "https://ward.test"
	appID     = "shop"
	secretKey = "sk_test"
	key       = "bk_0123456789abcdef0123456789abcdef"
	console   = "bell-console"
	masterKey = "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="
	adminKey  = "bk_admin0123456789abcdef0123456789abcd"
)

type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// natsServer is a NATS server with JetStream, on an address and with a store
// that stay the same when it is stopped and started again.
type natsServer struct {
	port int
	dir  string
	s    *server.Server
}

// newNATS returns a server for the test that has not started. Its port is
// below those that systems give to clients and to listeners on port 0: while
// nothing listens on it, one of those might take it.
func newNATS(t testing.TB) *natsServer {
	t.Helper()
	for range 100 {
		port := 20000 + rand.IntN(10000)
		l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			continue
		}
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
		n := &natsServer{port: port, dir: t.TempDir()}
		t.Cleanup(n.stop)
		return n
	}
	t.Fatal("no free port")
	return nil
}

func (n *natsServer) url() string { return "nats://127.0.0.1:" + strconv.Itoa(n.port) }

func (n *natsServer) start(t testing.TB) {
	t.Helper()
	s, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: n.port, JetStream: true, StoreDir: n.dir, NoLog: true, NoSigs: true})
	if err != nil {
		t.Fatal(err)
	}
	go s.Start()
	if !s.ReadyForConnections(10 * time.Second) {
		t.Fatal("NATS did not start")
	}
	n.s = s
}

func (n *natsServer) stop() {
	if n.s != nil {
		n.s.Shutdown()
		n.s.WaitForShutdown()
		n.s = nil
	}
}

// recorder collects what a fake provider is asked to send, and fails as
// it is told.
type recorder[T any] struct {
	mu    sync.Mutex
	got   []T
	fails map[string][]error // by address: the errors of the next attempts
	ch    chan T
}

func newRecorder[T any]() *recorder[T] {
	return &recorder[T]{fails: map[string][]error{}, ch: make(chan T, 100)}
}

// fail makes the next attempts to address fail with errs, in turn.
func (r *recorder[T]) fail(address string, errs ...error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fails[address] = append(r.fails[address], errs...)
}

func (r *recorder[T]) record(address string, v T) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if list := r.fails[address]; len(list) > 0 {
		r.fails[address] = list[1:]
		return list[0]
	}
	r.got = append(r.got, v)
	r.ch <- v
	return nil
}

// drain forgets what was sent and not yet waited for.
func (r *recorder[T]) drain() {
	for {
		select {
		case <-r.ch:
		default:
			return
		}
	}
}

// next waits for the next thing sent.
func (r *recorder[T]) next(t testing.TB) T {
	t.Helper()
	select {
	case v := <-r.ch:
		return v
	case <-time.After(10 * time.Second):
		t.Fatal("nothing sent")
		var zero T
		return zero
	}
}

// none checks that nothing is sent for a while.
func (r *recorder[T]) none(t testing.TB) {
	t.Helper()
	select {
	case v := <-r.ch:
		t.Fatalf("unexpected send: %+v", v)
	case <-time.After(300 * time.Millisecond):
	}
}

// mailer is the app's fake mail server.
type mailer struct{ *recorder[smtp.Mail] }

func (m mailer) Send(_ context.Context, id string, mail smtp.Mail) (string, error) {
	if err := m.record(mail.To, mail); err != nil {
		return "", err
	}
	return "<" + id + "@mail.test>", nil
}

// texter is the app's fake SMS provider.
type texter struct {
	*recorder[notifications.SMSMessage]
}

func (s texter) Send(_ context.Context, m notifications.SMSMessage) (string, error) {
	if err := s.record(m.To, m); err != nil {
		return "", err
	}
	return "sms-" + m.To, nil
}

// pusher is the app's fake push services: a token in fails answers its
// status.
type pusher struct {
	*recorder[pushed]
	mu       sync.Mutex
	statuses map[string]beam.Status
}

type pushed struct {
	Token        string
	Notification beam.Notification
}

func (p *pusher) Send(_ context.Context, n beam.Notification, targets ...beam.Target) beam.Results {
	p.mu.Lock()
	defer p.mu.Unlock()
	results := make(beam.Results, len(targets))
	for i, t := range targets {
		status, ok := p.statuses[t.Token]
		if !ok {
			status = beam.Sent
			_ = p.record(t.Token, pushed{Token: t.Token, Notification: n})
		}
		results[i] = beam.Result{Target: t, Status: status}
		if status != beam.Sent {
			results[i].Err = errors.New(status.String())
		}
	}
	return results
}

// receiver is the app's webhook endpoint, built on the SDK.
type receiver struct {
	mu     sync.Mutex
	events []string
	fail   bool
}

func (r *receiver) add(s string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fail {
		return errors.New("down")
	}
	r.events = append(r.events, s)
	return nil
}

// wait waits for an event whose description starts with prefix, and
// forgets it.
func (r *receiver) wait(t testing.TB, prefix string) {
	t.Helper()
	eventually(t, "webhook event "+prefix, func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		for i, s := range r.events {
			if strings.HasPrefix(s, prefix) {
				r.events = slices.Delete(r.events, i, i+1)
				return true
			}
		}
		return false
	})
}

// env is a running bell with its dependencies.
type env struct {
	t       testing.TB
	ward    *wardtest.Server
	signer  *seal.Signer
	mail    mailer
	text    texter
	push    *pusher
	hook    *receiver
	textKey hail.Secret
	addrs   map[string]net.Addr
	client  *bellsdk.Client
	nc      *natsgo.Conn
	db      *sql.DB
	log     *logBuffer
	chat    *chatPlatform
	// config is the file bell was started with.
	config string
	// old is the file that was imported, and told what the import said.
	old, told string
	// http is ward's HTTP API.
	http *httptest.Server
	// sweep is the AppSweep of the replicas that run starts.
	sweep time.Duration
}

const english = `
[order.shipped.email]
subject = "Order {order} shipped"
text = "Your order {order} is on its way."

[order.shipped.push]
title = "Order {order} shipped"
body = "Track it in the app."

[order.shipped.inbox]
title = "Order {order} shipped"
body = "It is on its way."

[order.shipped.sms]
text = "Order {order} shipped."

[team.alert]
wecom = { text = "{what} is down" }
dingtalk = { text = "{what} is down" }
feishu = { text = "{what} is down" }

[promo.sale.webhook]
title = "Sale"
body = "Half off {item}."
`

const chinese = `
[order.shipped.push]
title = "订单 {order} 已发货"
`

// start runs bell with its console on.
func start(t testing.TB) *env {
	t.Helper()
	return startWith(t, `[console]
app = "`+console+`"
cors_origins = ["https://console.test"]
`)
}

// startWith runs bell with more settings at the end of its configuration.
func startWith(t testing.TB, more string) *env {
	t.Helper()
	nats := newNATS(t)
	nats.start(t)
	return startOn(t, nats, more)
}

// startOn runs bell with nats, which need not run.
func startOn(t testing.TB, nats *natsServer, more string) *env {
	t.Helper()
	natsURL := nats.url()
	signingKey, err := seal.GenerateKey("EdDSA")
	if err != nil {
		t.Fatal(err)
	}
	ring, err := seal.NewKeyRing(signingKey)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := seal.NewSigner(seal.SignerConfig{Issuer: issuer, Keys: ring, Type: "at+jwt"})
	if err != nil {
		t.Fatal(err)
	}
	e := &env{
		t: t, ward: wardtest.Start(t, map[string]string{secretKey: appID, "rk_" + console: console}), signer: signer,
		mail: mailer{newRecorder[smtp.Mail]()}, text: texter{newRecorder[notifications.SMSMessage]()},
		push: &pusher{recorder: newRecorder[pushed](), statuses: map[string]beam.Status{}},
		hook: &receiver{}, textKey: hail.NewSecret(), log: &logBuffer{},
	}
	e.http = startWardHTTP(t, ring.Handler(time.Minute), e.ward)
	e.chat = startChat(t)
	hookSecret := hail.NewSecret()
	handler, err := bellsdk.Webhook{
		Secrets: []string{hookSecret.Encode()},
		Notification: func(_ context.Context, m event.Message[event.NotificationData]) error {
			return e.hook.add("notification " + m.Data.Template + " " + m.Data.Title + " " + m.Data.Body)
		},
		InboxCreated: func(_ context.Context, m event.Message[event.InboxItemData]) error {
			return e.hook.add("inbox.created " + m.Data.UserID + " " + m.Data.Title + " " + strconv.FormatInt(m.Data.UnreadCount, 10))
		},
		DeliveryFinished: func(_ context.Context, m event.Message[event.DeliveryData]) error {
			return e.hook.add("delivery.finished " + m.Data.NotificationID + " " + m.Data.Channel + " " + m.Data.State + " " + m.Data.Reason)
		},
	}.Handler()
	if err != nil {
		t.Fatal(err)
	}
	hooks := httptest.NewServer(handler)
	t.Cleanup(hooks.Close)

	database := casktest.URL(t, "BELL_TEST_DATABASE_URL")
	if e.db, err = sql.Open("pgx", database); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.db.Close() })

	dir, texts := t.TempDir(), t.TempDir()
	for name, text := range map[string]string{"en.toml": english, "zh-CN.toml": chinese} {
		if err := os.WriteFile(filepath.Join(texts, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// The apps come from a configuration of before they were in the database.
	legacy := fmt.Sprintf(`
limits = [{ channel = "sms", per = "recipient", limit = 3, window = "1h" }]

[[apps]]
id = "%[1]s"
name = "Shop"
keys = ["%[2]s"]
admin_keys = ["%[8]s"]
secret_key = "%[3]s"
sms_countries = ["+1", "+86"]

[apps.email]
addr = "smtp.shop.example:587"
username = "shop"
password = "smtp-secret"
from = "Shop <no-reply@shop.example>"

[apps.sms.twilio]
account_sid = "AC1"
password = "twilio-secret"
from = "+15005550006"

[apps.push.wns]
tenant_id = "tenant"
client_id = "client"
client_secret = "wns-secret"

[apps.webhook]
enabled = true
url = "%[4]s"
secrets = ["%[5]s"]
events = ["inbox.*", "delivery.*"]

[apps.wecom]
enabled = true
corp_id = "ww1"
agent_id = 1000002
secret = "wecom-secret"
endpoint = "%[7]s"
groups = { ops = { url = "%[7]s/wecom-robot?key=topsecret" } }

[apps.dingtalk]
enabled = true
groups = { ops = { url = "%[7]s/dingtalk-robot?access_token=topsecret", secret = "SEC1" } }

[apps.feishu]
enabled = true
app_id = "cli_1"
app_secret = "feishu-secret"
endpoint = "%[7]s"
accounts_endpoint = "%[7]s"

[apps.wechat]
enabled = true
app_id = "wx1"
app_secret = "wechat-secret"
endpoint = "%[7]s"

[[apps]]
id = "blog"
admin_keys = ["bk_adminadminadminadminadminadminblog"]
keys = ["bk_blogblogblogblogblogblogblogblogblog"]

[templates]
dir = "%[6]s"

[[templates.categories]]
name = "orders"

[[templates.categories]]
name = "promo"

[[templates.list]]
name = "order.shipped"
category = "orders"
channels = ["inbox", "push"]
fallback = { push = "email", email = "sms" }

[[templates.list]]
name = "team.alert"
category = "orders"
channels = ["wecom", "dingtalk", "feishu", "wechat"]
wechat = { template = "TPL", params = { thing1 = "what" } }

[[templates.list]]
name = "promo.sale"
category = "promo"
channels = ["webhook"]
`, appID, key, secretKey, hooks.URL, hookSecret.Encode(), texts, e.chat.URL, adminKey)
	config := fmt.Sprintf(`
[secrets]
key = "%[1]s"

[channels]
allow_networks = ["127.0.0.0/8"]

[auth]
issuer = "%[2]s"
jwks_url = "%[3]s"
gateway_secrets = ["`+gatewaySecret+`"]

[ward]
address = "%[4]s"
insecure = true

[ward.texts]
secrets = ["%[5]s"]

[database]
url = "%[6]s"

[nats]
url = "%[7]s"

[events]
enabled = true

[till]
enabled = true

[delivery]
interval = "100ms"
max_attempts = 3
retry_delay = "50ms"
max_retry_delay = "100ms"

[http]
addr = "127.0.0.1:0"

[grpc]
addr = "127.0.0.1:0"

[internal]
addr = "127.0.0.1:0"

[log]
level = "debug"

[lifecycle]
shutdown_timeout = "10s"

%[8]s`, masterKey, issuer, e.http.URL+"/.well-known/jwks.json", e.ward.Addr, e.textKey.Encode(), database, natsURL, more)
	path := filepath.Join(dir, "bell.toml")
	e.config = path
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}

	old := filepath.Join(dir, "old.toml")
	if err := os.WriteFile(old, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	var told bytes.Buffer
	if err := bell.Import(t.Context(), []string{old, "-yes", "-config", path}, bell.Options{Log: e.log, Lookup: noEnv}, &told); err != nil {
		t.Fatalf("import: %v\n%s", err, &told)
	}
	e.old, e.told = old, told.String()
	e.run(path)
	if e.client, err = bellsdk.Dial(bellsdk.ClientConfig{Address: e.addrs["grpc"].String(), Key: key, Insecure: true}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.client.Close() })
	if e.nc, err = natsgo.Connect(natsURL, natsgo.RetryOnFailedConnect(true), natsgo.MaxReconnects(-1), natsgo.ReconnectWait(100*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.nc.Close)
	return e
}

// gatewaySecret is what a gateway in front of bell signs identities with.
const gatewaySecret = "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="

func noEnv(string) (string, bool) { return "", false }

// run runs bell with the configuration at path, as one replica more, and
// calls it from then on.
func (e *env) run(path string) {
	t := e.t
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan map[string]net.Addr, 1)
	done := make(chan error, 1)
	go func() {
		done <- bell.Run(ctx, []string{"-config", path}, bell.Options{
			Version: "test", Log: e.log,
			Lookup:  noEnv,
			Started: func(a map[string]net.Addr) { started <- a },
			Opened:  e.opened, AppSweep: e.sweep,
		})
	}()
	select {
	case e.addrs = <-started:
	case err := <-done:
		cancel()
		t.Fatalf("bell did not start: %v\n%s", err, e.log)
	case <-time.After(30 * time.Second):
		cancel()
		t.Fatalf("bell did not start in time\n%s", e.log)
	}
	t.Cleanup(func() {
		// The server waits seconds for a connection that a client opened and
		// never used, as one does when an earlier one frees up meanwhile.
		http.DefaultClient.CloseIdleConnections()
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("bell stopped with %v", err)
			}
		case <-time.After(30 * time.Second):
			t.Error("bell did not stop")
		}
		if t.Failed() {
			t.Log(e.log)
		}
	})
}

// opened puts the fakes in the place of the providers of the app and of the
// console's.
func (e *env) opened(app string, c notify.Channel, o *providers.Opened) {
	if app != appID && app != console {
		return
	}
	switch c {
	case notify.Email:
		o.Mailer = e.mail
	case notify.SMS:
		o.SMS, o.Poller = e.text, nil
	case notify.Push:
		o.Push = e.push
	}
}

// startWardHTTP is what ward serves over HTTP: its keys, the names of its
// apps, and its users, none of whom there is, to who has a key of an app.
func startWardHTTP(t testing.TB, keys http.Handler, fake *wardtest.Server) *httptest.Server {
	t.Helper()
	names := map[string]string{appID: "Shop", "blog": "Blog", "forum": "Forum", console: "Bell", keptApp: "Kept"}
	mux := http.NewServeMux()
	mux.Handle("GET /.well-known/jwks.json", keys)
	mux.HandleFunc("GET /oauth2/apps", func(w http.ResponseWriter, r *http.Request) {
		apps := []map[string]string{}
		for _, id := range r.URL.Query()["app_id"] {
			if name := names[id]; name != "" && !fake.Gone(id) {
				apps = append(apps, map[string]string{"app_id": id, "name": name})
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"apps": apps})
	})
	mux.HandleFunc("POST /oauth2/revoke", func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("client_secret") != "sk_"+r.FormValue("client_id") {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":"invalid_client"}`)
		}
	})
	// rk_<app> only reads, and ward would say of rk_full_<app> that it does not.
	mux.HandleFunc("GET /v1/access/key", func(w http.ResponseWriter, r *http.Request) {
		app, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer rk_")
		if !ok || fake.Revoked("rk_"+app) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		app, full := strings.CutPrefix(app, "full_")
		_ = json.NewEncoder(w).Encode(map[string]any{"appId": app, "readOnly": !full})
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

// user adds a user of the app to ward.
func (e *env) user(id string, u wardtest.User, devices ...string) {
	e.ward.SetUser(appID, id, u)
	var targets []wardtest.Target
	for i, d := range devices {
		targets = append(targets, wardtest.Target{SessionID: "s-" + strconv.Itoa(i), Provider: "fcm", Token: d})
	}
	e.ward.SetTargets(appID, id, targets...)
}

// token is an access token of user.
func (e *env) token(user string) string {
	e.t.Helper()
	tok, err := e.signer.Sign(context.Background(), seal.Token{Subject: user, Audience: []string{appID}, TTL: time.Hour, Extra: map[string]any{"sid": "s-1"}})
	if err != nil {
		e.t.Fatal(err)
	}
	return tok
}

// operator is an access token of the console's app for user, who has roles
// in it.
func (e *env) operator(user string, roles ...string) string {
	e.t.Helper()
	tok, err := e.signer.Sign(context.Background(), seal.Token{Subject: user, Audience: []string{console}, TTL: time.Hour, Extra: map[string]any{
		"sid": "s-1", "roles": roles, "preferred_username": "name-of-" + user,
	}})
	if err != nil {
		e.t.Fatal(err)
	}
	return tok
}

// call makes an HTTP call of the API with the authorization auth, and
// decodes the answer into out.
func (e *env) call(method, path, auth string, body any, out any) int {
	e.t.Helper()
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			e.t.Fatal(err)
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(e.t.Context(), method, "http://"+e.addrs["http"].String()+path, reader)
	if err != nil {
		e.t.Fatal(err)
	}
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, _ := io.ReadAll(resp.Body)
	if out != nil && resp.StatusCode < 300 {
		if err := json.Unmarshal(data, out); err != nil {
			e.t.Fatalf("%s %s: %v: %s", method, path, err, data)
		}
	}
	return resp.StatusCode
}

// postText posts a text to bell as ward would, signed with secret.
func (e *env) postText(id string, body any, secret hail.Secret) int {
	e.t.Helper()
	return e.postHook("/hooks/ward/sms", id, body, secret)
}

// postHook posts a webhook to bell's internal listener, signed with secret.
func (e *env) postHook(path, id string, body any, secret hail.Secret) int {
	e.t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		e.t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(e.t.Context(), http.MethodPost, "http://"+e.addrs["internal"].String()+path, bytes.NewReader(b))
	if err != nil {
		e.t.Fatal(err)
	}
	at := time.Now()
	req.Header.Set(hail.HeaderID, id)
	req.Header.Set(hail.HeaderTimestamp, strconv.FormatInt(at.Unix(), 10))
	req.Header.Set(hail.HeaderSignature, hail.Sign(id, at, b, secret))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

// settled waits until no delivery of notification id is pending, and
// returns it.
func (e *env) settled(id string) *bellv1.Notification {
	e.t.Helper()
	var n *bellv1.Notification
	eventually(e.t, "notification "+id+" settled", func() bool {
		var err error
		n, err = e.client.Notification(e.t.Context(), id)
		if err != nil || n.GetState() != bellv1.NotificationState_NOTIFICATION_STATE_PLANNED {
			return false
		}
		return !slices.ContainsFunc(n.GetDeliveries(), func(d *bellv1.Delivery) bool {
			return d.GetState() == bellv1.DeliveryState_DELIVERY_STATE_PENDING
		})
	})
	return n
}

// states describes the deliveries of n, as "<channel> <state> <reason>" in
// their order.
func states(n *bellv1.Notification) []string {
	var out []string
	for _, d := range n.GetDeliveries() {
		s := strings.ToLower(strings.TrimPrefix(d.GetChannel().String(), "CHANNEL_")) + " " +
			strings.ToLower(strings.TrimPrefix(d.GetState().String(), "DELIVERY_STATE_"))
		if d.GetReason() != "" {
			s += " " + d.GetReason()
		}
		out = append(out, s)
	}
	return out
}

func eventually(t testing.TB, what string, ok func() bool) {
	t.Helper()
	// bell subscribes and publishes again within half a minute of an outage.
	deadline := time.Now().Add(45 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out: %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// refused is an error a provider returns for what it will never take.
var refused = resil.Stop(errors.New("refused"))

// errTransient is an error a provider returns for what may pass.
var errTransient = errors.New("try later")
