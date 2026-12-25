package bell

import (
	"bytes"
	"encoding/base64"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/beam"
	"github.com/luminyra/dove/smtp"
	"github.com/luminyra/hail"
)

func lookup(env map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := env[k]; return v, ok }
}

const minimal = `
apps = [{ id = "shop", keys = ["bk_0123456789abcdef0123456789abcdef"] }]
auth = { issuer = "https://ward.test" }
database = { url = "postgres://bell@localhost/bell" }
`

// app adds settings, such as `secret_key = "sk_1"`, to the app of minimal.
func app(settings string) string {
	return strings.Replace(minimal, `keys = [`, settings+`, keys = [`, 1)
}

// load loads config, the TOML of a configuration file, with env.
func load(t *testing.T, config string, env map[string]string) (Config, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "bell.toml")
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	return Load([]string{"-config", path}, lookup(env), &out)
}

func TestLoad(t *testing.T) {
	cfg, err := load(t, minimal, map[string]string{"BELL_DELIVERY_CONCURRENCY": "4"})
	if err != nil {
		t.Fatal(err)
	}
	if tl := cfg.Till; tl.Enabled || tl.Stream != "TILL_EVENTS" || tl.SubjectPrefix != "till.events" || tl.Group != "bell" || tl.Concurrency != 4 {
		t.Errorf("till defaults: %+v", tl)
	}
	if k := cfg.Coffer; k.Enabled || k.Stream != "COFFER_EVENTS" || k.SubjectPrefix != "coffer.events" || k.Group != "bell" || k.Concurrency != 4 || k.CheckEvery != time.Minute {
		t.Errorf("coffer defaults: %+v", k)
	}
	if w := cfg.Ward; w.Events != (WardEvents{Stream: "WARD_EVENTS", SubjectPrefix: "ward.events", Group: "bell"}) || w.Webhook.Path != "/hooks/ward" || cfg.hearsDeletions() {
		t.Errorf("ward defaults: %+v", w)
	}
	if cfg.Delivery.Concurrency != 4 || cfg.Ward.Texts.Path != "/hooks/ward/sms" || cfg.Templates.DefaultLocale != "en" || cfg.HTTP.Addr != ":8080" {
		t.Errorf("defaults: %+v", cfg)
	}
	if ids := cfg.AppIDs(); len(ids) != 1 || ids[0] != "shop" {
		t.Errorf("AppIDs: %v", ids)
	}
	if len(cfg.SecretKeys()) != 0 || len(cfg.Keys()["shop"]) != 1 {
		t.Error("keys")
	}
	if len(cfg.AdminKeys()["shop"]) != 0 {
		t.Error("an admin key by default")
	}
	apps := cfg.apps(Options{})
	if a := apps["shop"]; a.Email || a.SMS || a.Push || a.Webhook {
		t.Errorf("apps: %+v", a)
	}
	if err := CheckTemplates(cfg); err != nil {
		t.Error(err)
	}
	cfg.Templates.Dir = t.TempDir()
	cfg.Templates.List = append(cfg.Templates.List, cfg.Templates.List...)
	cfg.Templates.DefaultLocale = "fr"
	if err := CheckTemplates(cfg); err == nil {
		t.Error("templates without the default locale")
	}
	// Consul, when its key is set, is a source; an unreachable one fails.
	program, triggers := Program(lookup(map[string]string{"BELL_CONSUL_KEY": "bell/config", "BELL_CONSUL_ADDR": "127.0.0.1:1"}))
	if len(program.Sources) != 1 || len(triggers) != 1 {
		t.Errorf("consul: %+v %v", program, triggers)
	}
	if program, _ := Program(nil); len(program.Sources) != 0 {
		t.Error("consul without a key")
	}
	if _, err := WatchConfig([]string{"-config", filepath.Join(t.TempDir(), "none.toml")}, lookup(nil), &bytes.Buffer{}); err == nil {
		t.Error("watched a missing file")
	}
}

func TestDisabledWebhook(t *testing.T) {
	// A webhook not enabled is not checked, so a half-filled one loads, and
	// nothing is sent to it.
	for _, w := range []string{
		`webhook = { url = "ftp://x", secrets = ["nope"], events = ["user.created"] }`,
		`webhook = { enabled = false, url = "", secrets = ["whsec_c2hvcnQ="] }`,
		`webhook = {}`,
	} {
		cfg, err := load(t, app(w), nil)
		if err != nil {
			t.Fatalf("%s: %v", w, err)
		}
		if cfg.Apps[0].webhook() != nil || cfg.apps(Options{})["shop"].Webhook || len(cfg.endpoints()) != 0 {
			t.Errorf("%s: sent to a disabled webhook", w)
		}
	}
	// Enabled, the same settings are checked.
	if _, err := load(t, app(`webhook = { enabled = true, url = "ftp://x", secrets = ["nope"] }`), nil); err == nil ||
		!strings.Contains(err.Error(), "apps[0].webhook.url") || !strings.Contains(err.Error(), "apps[0].webhook.secrets[0]") {
		t.Errorf("enabled webhook: %v", err)
	}
}

func TestChats(t *testing.T) {
	all := `wecom = { %[1]s, corp_id = "ww1", agent_id = 1000002, secret = "s", groups = { ops = { url = "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=k" } } }, ` +
		`dingtalk = { %[1]s, groups = { ops = { url = "https://oapi.dingtalk.com/robot/send?access_token=t", secret = "SEC1" } } }, ` +
		`feishu = { %[1]s, app_id = "cli_1", app_secret = "s" }, wechat = { %[1]s, app_id = "wx1", app_secret = "s" }`
	cfg, err := load(t, app(strings.ReplaceAll(all, "%[1]s", "enabled = true")), nil)
	if err != nil {
		t.Fatal(err)
	}
	chats := cfg.apps(Options{})["shop"].Chats
	if len(chats) != 4 || !chats["wecom"].People || len(chats["wecom"].Groups) != 1 || chats["dingtalk"].People || chats["dingtalk"].Groups[0] != "ops" ||
		!chats["feishu"].People || chats["wechat"].Account != "wx1" {
		t.Errorf("chats: %+v", chats)
	}
	senders, err := providers(cfg, Options{}, slog.New(slog.DiscardHandler), nil)
	if err != nil || len(senders["shop"].Chats) != 4 {
		t.Errorf("senders: %+v %v", senders, err)
	}
	// Off by default, when nothing of them is checked.
	for _, off := range []string{strings.ReplaceAll(all, "%[1]s", "enabled = false"), `wecom = {}, dingtalk = { client_id = "x" }, feishu = {}, wechat = {}`} {
		cfg, err := load(t, app(off), nil)
		if err != nil || len(cfg.apps(Options{})["shop"].Chats) != 0 {
			t.Errorf("disabled: %v", err)
		}
	}
	// No secret is shown.
	for _, on := range []string{`wecom = { enabled = true, groups = { ops = { url = "http://example.com/topsecret" } } }`} {
		if _, err := load(t, app(on), nil); err == nil || strings.Contains(err.Error(), "topsecret") {
			t.Errorf("a robot's URL shown: %v", err)
		}
	}
}

func TestPush(t *testing.T) {
	cfg, err := load(t, app(`push = { ttl = "1h", wns = { tenant_id = "t", client_id = "c", client_secret = "s" } }`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.apps(Options{})["shop"].Push {
		t.Error("an app with WNS has no push")
	}
	senders, err := providers(cfg, Options{}, slog.New(slog.DiscardHandler), nil)
	if err != nil {
		t.Fatal(err)
	}
	router, ok := senders["shop"].Push.(*beam.Router)
	if !ok || len(router.Senders) != 1 || router.Senders["wns"] == nil || senders["shop"].PushTTL != time.Hour {
		t.Errorf("%+v", senders["shop"])
	}
}

func TestValidate(t *testing.T) {
	secret := hail.NewSecret().Encode()
	gateway := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("g", 32)))
	good := strings.Replace(app(`secret_key = "sk_shop", email = { addr = "smtp.example.com:587", from = "Shop <noreply@example.com>" }, `+
		`sms = { twilio = { account_sid = "AC1", password = "p", from = "+15005550006" } }, sms_countries = ["+86"], push = { ttl = "1h" }, `+
		`webhook = { enabled = true, url = "https://shop.example.com/hooks", secrets = ["`+secret+`"], events = ["delivery.finished", "inbox.*"] }`),
		`auth = { issuer = "https://ward.test" }`, `auth = { issuer = "https://ward.test", jwks_url = "http://127.0.0.1:8081/.well-known/jwks.json", gateway_secrets = ["`+gateway+`"] }`, 1) + `
ward = { address = "ward:9090", texts = { secrets = ["` + secret + `"] } }
limits = [{ channel = "sms", per = "recipient", limit = 5, window = "1h" }]
events = { enabled = true }
`
	cfg, err := load(t, good, nil)
	if err != nil {
		t.Fatal(err)
	}
	discovered := strings.Replace(good, `address = "ward:9090"`, `address = "disc:///ward"`, 1) + "discovery = { enabled = true, address = \"bell:9090\" }\n"
	if cfg, err := load(t, discovered, nil); err != nil || cfg.Discovery.Address != "bell:9090" || cfg.Discovery.Announce.Timeout != 5*time.Second {
		t.Fatal(cfg.Discovery, err)
	}
	if a := cfg.apps(Options{})["shop"]; !a.Email || !a.SMS || a.Push || !a.Webhook {
		t.Errorf("apps: %+v", a)
	}
	// Defaults apply inside the list of apps too.
	if e := cfg.Apps[0].Email.SMTP(); e.Security != smtp.StartTLS || e.Timeout != 30*time.Second {
		t.Errorf("email defaults: %+v", e)
	}
	if ep := cfg.Apps[0].Webhook.Endpoint(); len(ep.Secrets) != 1 || !ep.Accepts("notification") || !ep.Accepts("inbox.read") || ep.Accepts("other") {
		t.Errorf("endpoint: %+v", ep)
	}

	if eps := cfg.endpoints(); len(eps) != 1 || eps["shop"].URL != "https://shop.example.com/hooks" {
		t.Errorf("endpoints: %+v", eps)
	}

	for name, c := range map[string]struct{ config, field string }{
		"no apps":           {"auth = { issuer = \"https://ward.test\" }\ndatabase = { url = \"postgres://x/y\" }\n", "apps"},
		"app id":            {strings.Replace(minimal, `id = "shop"`, `id = "a/b"`, 1), "apps[0].id"},
		"twice":             {strings.Replace(minimal, "apps = [", `apps = [{ id = "shop", keys = ["bk_ffffffffffffffffffffffffffffffffff"] }, `, 1), "apps[1].id"},
		"no keys":           {strings.Replace(minimal, `keys = ["bk_0123456789abcdef0123456789abcdef"]`, "keys = []", 1), "apps[0].keys"},
		"short key":         {strings.Replace(minimal, "bk_0123456789abcdef0123456789abcdef", "bk_short", 1), "apps[0].keys[0]"},
		"key twice":         {strings.Replace(minimal, "bk_0123456789abcdef0123456789abcdef", `bk_0123456789abcdef0123456789abcdef", "bk_0123456789abcdef0123456789abcdef`, 1), "apps[0].keys[1]"},
		"short admin key":   {app(`admin_keys = ["bk_short"]`), "apps[0].admin_keys[0]"},
		"admin key twice":   {app(`admin_keys = ["bk_0123456789abcdef0123456789abcdef"]`), "apps[0].admin_keys[0]"},
		"secret key":        {app(`secret_key = "nope"`), "apps[0].secret_key"},
		"ward address":      {app(`secret_key = "sk_x"`), "ward.address"},
		"ward undiscovered": {app(`secret_key = "sk_x"`) + `ward = { address = "disc:///ward" }` + "\n", "ward.address"},
		"ward service":      {app(`secret_key = "sk_x"`) + `ward = { address = "disc:///" }` + "\ndiscovery = { enabled = true }\n", "ward.address"},
		"discovery":         {minimal + `discovery = { enabled = true, address = "0.0.0.0:9090" }` + "\n", "discovery.address"},
		"email":             {app(`email = { from = "x" }`), "apps[0].email"},
		"email security":    {app(`email = { addr = "m:25", from = "a@b.c", security = "ssl" }`), "apps[0].email"},
		"sms":               {app(`sms = {}`), "apps[0].sms"},
		"countries":         {app(`sms_countries = ["86"]`), "apps[0].sms_countries[0]"},
		"apns":              {app(`push = { apns = {} }`), "apps[0].push.apns"},
		"apns sandbox":      {app(`push = { apns_sandbox = {} }`), "apps[0].push.apns_sandbox"},
		"fcm":               {app(`push = { fcm = {} }`), "apps[0].push.fcm"},
		"wns":               {app(`push = { wns = {} }`), "apps[0].push.wns"},
		"ttl":               {app(`push = { ttl = "-1s" }`), "apps[0].push.ttl"},
		"wecom":             {app(`wecom = { enabled = true }`), "apps[0].wecom"},
		"dingtalk":          {app(`dingtalk = { enabled = true, client_id = "x" }`), "apps[0].dingtalk"},
		"feishu":            {app(`feishu = { enabled = true, app_id = "x" }`), "apps[0].feishu"},
		"wechat":            {app(`wechat = { enabled = true, app_id = "x" }`), "apps[0].wechat"},
		"webhook url":       {app(`webhook = { enabled = true, url = "ftp://x", secrets = ["` + secret + `"] }`), "apps[0].webhook.url"},
		"webhook secrets":   {app(`webhook = { enabled = true, url = "https://x" }`), "apps[0].webhook.secrets"},
		"webhook secret":    {app(`webhook = { enabled = true, url = "https://x", secrets = ["nope"] }`), "apps[0].webhook.secrets[0]"},
		"webhook events":    {app(`webhook = { enabled = true, url = "https://x", secrets = ["` + secret + `"], events = ["user.created"] }`), "apps[0].webhook.events[0]"},
		"ward timeout":      {minimal + `ward = { timeout = "-1s" }` + "\n", "ward.timeout"},
		"texts path":        {minimal + `ward = { texts = { path = "hooks" } }` + "\n", "ward.texts.path"},
		"texts secret":      {minimal + `ward = { texts = { secrets = ["nope"] } }` + "\n", "ward.texts.secrets[0]"},
		"texts internal":    {minimal + `ward = { texts = { secrets = ["` + secret + `"] } }` + "\ninternal = { disabled = true }\n", "ward.texts"},
		"limit channel":     {minimal + `limits = [{ channel = "fax", per = "app", limit = 1, window = "1s" }]` + "\n", "limits[0].channel"},
		"limit per":         {minimal + `limits = [{ channel = "sms", per = "day", limit = 1, window = "1s" }]` + "\n", "limits[0].per"},
		"limit":             {minimal + `limits = [{ channel = "sms", per = "app" }]` + "\n", "limits[0]"},
		"http":              {minimal + `http = { addr = "nope" }` + "\n", "http.addr"},
		"grpc":              {minimal + `grpc = { addr = "nope" }` + "\n", "grpc.addr"},
		"internal":          {minimal + `internal = { addr = "nope" }` + "\n", "internal.addr"},
		"issuer":            {strings.Replace(minimal, "https://ward.test", "ward", 1), "auth.issuer"},
		"jwks url":          {strings.Replace(minimal, `"https://ward.test" }`, `"https://ward.test", jwks_url = "nope" }`, 1), "auth.jwks_url"},
		"jwks http":         {strings.Replace(minimal, `"https://ward.test" }`, `"https://ward.test", jwks_url = "http://ward/jwks" }`, 1), "auth.jwks_url"},
		"issuer http":       {strings.Replace(minimal, "https://ward.test", "http://ward:8081", 1), "auth.issuer"},
		"leeway":            {strings.Replace(minimal, `"https://ward.test" }`, `"https://ward.test", leeway = "-1s" }`, 1), "auth.leeway"},
		"gateway":           {strings.Replace(minimal, `"https://ward.test" }`, `"https://ward.test", gateway_secrets = ["c2hvcnQ="] }`, 1), "auth.gateway_secrets[0]"},
		"delivery":          {minimal + "delivery = { max_attempts = 0 }\n", "delivery"},
		"connections":       {strings.Replace(minimal, `"postgres://bell@localhost/bell" }`, `"postgres://x/y", max_open_conns = 4 }`, 1), "database.max_open_conns"},
		"webhooks":          {minimal + `webhooks = { lifetime = "-1s" }` + "\n", "webhooks"},
		"events prefix":     {minimal + `events = { enabled = true, subject_prefix = "a.*" }` + "\n", "events.subject_prefix"},
		"events stream":     {minimal + `events = { enabled = true, stream = "a.b" }` + "\n", "events.stream"},
		"till prefix":       {minimal + `till = { enabled = true, subject_prefix = "a.>" }` + "\n", "till.subject_prefix"},
		"till stream":       {minimal + `till = { enabled = true, stream = "" }` + "\n", "till.stream"},
		"till group":        {minimal + `till = { enabled = true, group = "a b" }` + "\n", "till.group"},
		"till events":       {minimal + `till = { enabled = true, events = ["payment.failed"] }` + "\n", "till.events[0]"},
		"till concurrency":  {minimal + `till = { enabled = true, concurrency = 0 }` + "\n", "till.concurrency"},
		"coffer prefix":     {minimal + `coffer = { enabled = true, subject_prefix = "" }` + "\n", "coffer.subject_prefix"},
		"coffer stream":     {minimal + `coffer = { enabled = true, stream = "a.b" }` + "\n", "coffer.stream"},
		"coffer group":      {minimal + `coffer = { enabled = true, group = "*" }` + "\n", "coffer.group"},
		"coffer at once":    {minimal + `coffer = { enabled = true, concurrency = 0 }` + "\n", "coffer.concurrency"},
		"coffer checks":     {minimal + `coffer = { check_every = "0s" }` + "\n", "coffer.check_every"},
		"ward stream":       {minimal + `ward = { events = { enabled = true, stream = "a b" } }` + "\n", "ward.events.stream"},
		"ward group":        {minimal + `ward = { events = { enabled = true, group = "" } }` + "\n", "ward.events.group"},
		"ward path":         {minimal + `ward = { webhook = { path = "hooks" } }` + "\n", "ward.webhook.path"},
		"ward one path":     {minimal + `ward = { texts = { secrets = ["whsec_MDEyMzQ1Njc4OWFiY2RlZg=="] }, webhook = { path = "/hooks/ward/sms", secrets = ["whsec_MDEyMzQ1Njc4OWFiY2RlZg=="] } }` + "\n", "ward.webhook.path"},
		"ward secret":       {minimal + `ward = { webhook = { secrets = ["x"] } }` + "\n", "ward.webhook.secrets[0]"},
		"ward app secret":   {minimal + `ward = { webhook = { app_secrets = { shop = ["x"] } } }` + "\n", "ward.webhook.app_secrets.shop[0]"},
		"ward app":          {minimal + `ward = { webhook = { app_secrets = { blog = ["whsec_MDEyMzQ1Njc4OWFiY2RlZg=="] } } }` + "\n", "ward.webhook.app_secrets.blog"},
		"ward no listener":  {minimal + `ward = { webhook = { secrets = ["whsec_MDEyMzQ1Njc4OWFiY2RlZg=="] } }` + "\n" + `internal = { disabled = true }` + "\n", "ward.webhook"},
		"events":            {minimal + "events = { enabled = true, concurrency = 0 }\n", "events"},
		"audit retention":   {minimal + `retention = { audit = "0s" }` + "\n", "retention"},
		"console app":       {minimal + `console = { app = "a/b" }` + "\n", "console.app"},
		"console served":    {minimal + `console = { app = "shop" }` + "\n", "console.app"},
		"console off":       {minimal + `console = { cors_origins = ["https://c.example.com"] }` + "\n", "console.app"},
		"console role":      {minimal + `console = { app = "c", viewer_roles = [" "] }` + "\n", "console.viewer_roles[0]"},
		"console no roles":  {minimal + `console = { app = "c", admin_roles = [], viewer_roles = [] }` + "\n", "console.admin_roles"},
		"console any":       {minimal + `console = { app = "c", cors_origins = ["*"] }` + "\n", "console.cors_origins[0]"},
		"console wildcard":  {minimal + `console = { app = "c", cors_origins = ["https://*.example.com"] }` + "\n", "console.cors_origins[0]"},
		"console path":      {minimal + `console = { app = "c", cors_origins = ["https://c.example.com/"] }` + "\n", "console.cors_origins[0]"},
		"console null":      {minimal + `console = { app = "c", cors_origins = ["null"] }` + "\n", "console.cors_origins[0]"},
		"console case":      {minimal + `console = { app = "c", cors_origins = ["https://C.example.com"] }` + "\n", "console.cors_origins[0]"},
		"retention":         {minimal + `retention = { every = "-1s" }` + "\n", "retention"},
	} {
		_, err := load(t, c.config, nil)
		if err == nil || !strings.Contains(err.Error(), c.field) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// ward's keys are not read over plain http from another machine, unless the
// configuration says so.
func TestPlainHTTP(t *testing.T) {
	for name, auth := range map[string]string{
		"loopback":         `issuer = "http://localhost:8081"`,
		"allowed":          `issuer = "http://ward:8081", jwks = { allow_http = true }`,
		"issuer elsewhere": `issuer = "http://ward:8081", jwks_url = "https://ward.internal/jwks"`,
	} {
		if _, err := load(t, strings.Replace(minimal, `issuer = "https://ward.test"`, auth, 1), nil); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestValidSubject(t *testing.T) {
	if !validSubject("bell.events") || validSubject("bell..events") || validSubject("bell.>") {
		t.Error("validSubject")
	}
}
