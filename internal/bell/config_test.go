package bell

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/hail"
)

const sealKey = "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="

func lookup(env map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := env[k]; return v, ok }
}

// mailSecret signs what ward posts.
var mailSecret = hail.NewSecret().Encode()

const minimal = `
secrets = { key = "MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY=" }
auth = { issuer = "https://ward.test" }
database = { url = "postgres://bell@localhost/bell" }
`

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
	if cfg.Delivery.Concurrency != 4 || cfg.Ward.Texts.Path != "/hooks/ward/sms" || cfg.HTTP.Addr != ":8080" {
		t.Errorf("defaults: %+v", cfg)
	}
	if keys, err := cfg.keyring(); err != nil || !strings.HasPrefix(keys.SealString("x", ""), "benc1:1:") {
		t.Errorf("keyring: %v", err)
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

func TestValidate(t *testing.T) {
	secret := hail.NewSecret().Encode()
	gateway := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("g", 32)))
	good := strings.Replace(minimal,
		`auth = { issuer = "https://ward.test" }`, `auth = { issuer = "https://ward.test", jwks_url = "http://127.0.0.1:8081/.well-known/jwks.json", gateway_secrets = ["`+gateway+`"] }`, 1) + `
ward = { address = "ward:9090", texts = { secrets = ["` + secret + `"] } }
channels = { allow_networks = ["10.0.0.0/8", "fd00::/8"] }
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
	if len(cfg.Channels.AllowNetworks) != 2 {
		t.Errorf("channels: %+v", cfg.Channels)
	}

	for name, c := range map[string]struct{ config, field string }{
		"ward mail path":        {minimal + `ward = { mail = { path = "/hooks/ward/sms", app = "shop", secrets = ["` + mailSecret + `"] }, texts = { secrets = ["` + mailSecret + `"] } }` + "\n", "ward.mail.path"},
		"ward mail secret":      {minimal + `ward = { mail = { app = "shop", secrets = ["x"] } }` + "\n", "ward.mail.secrets[0]"},
		"ward mail app":         {minimal + `ward = { mail = { secrets = ["` + mailSecret + `"] } }` + "\n", "ward.mail.app"},
		"ward mail console":     {minimal + `console = { app = "ops" }` + "\n" + `ward = { mail = { app = "ops", secrets = ["` + mailSecret + `"] } }` + "\n", "ward.mail.app"},
		"ward mail alert":       {minimal + `ward = { mail = { alert = { limit = 5, window = "0s" } } }` + "\n", "ward.mail.alert"},
		"ward retention":        {minimal + `retention = { ward_mail = "0s" }` + "\n", "retention"},
		"ward undiscovered":     {minimal + `ward = { address = "disc:///ward" }` + "\n", "ward.address"},
		"ward service":          {minimal + `ward = { address = "disc:///" }` + "\ndiscovery = { enabled = true }\n", "ward.address"},
		"discovery":             {minimal + `discovery = { enabled = true, address = "0.0.0.0:9090" }` + "\n", "discovery.address"},
		"secrets key":           {strings.Replace(minimal, sealKey, "nope", 1), "secrets.key"},
		"moved to the database": {minimal + `apps = [{ id = "shop" }]` + "\n", "apps"},
		"network":               {minimal + `channels = { allow_networks = ["10.0.0.1/33"] }` + "\n", "allow_networks"},
		"ward timeout":          {minimal + `ward = { timeout = "-1s" }` + "\n", "ward.timeout"},
		"texts path":            {minimal + `ward = { texts = { path = "hooks" } }` + "\n", "ward.texts.path"},
		"texts secret":          {minimal + `ward = { texts = { secrets = ["nope"] } }` + "\n", "ward.texts.secrets[0]"},
		"texts internal":        {minimal + `ward = { texts = { secrets = ["` + secret + `"] } }` + "\ninternal = { disabled = true }\n", "ward.texts"},
		"http":                  {minimal + `http = { addr = "nope" }` + "\n", "http.addr"},
		"grpc":                  {minimal + `grpc = { addr = "nope" }` + "\n", "grpc.addr"},
		"internal":              {minimal + `internal = { addr = "nope" }` + "\n", "internal.addr"},
		"issuer":                {strings.Replace(minimal, "https://ward.test", "ward", 1), "auth.issuer"},
		"jwks url":              {strings.Replace(minimal, `"https://ward.test" }`, `"https://ward.test", jwks_url = "nope" }`, 1), "auth.jwks_url"},
		"jwks http":             {strings.Replace(minimal, `"https://ward.test" }`, `"https://ward.test", jwks_url = "http://ward/jwks" }`, 1), "auth.jwks_url"},
		"issuer http":           {strings.Replace(minimal, "https://ward.test", "http://ward:8081", 1), "auth.issuer"},
		"leeway":                {strings.Replace(minimal, `"https://ward.test" }`, `"https://ward.test", leeway = "-1s" }`, 1), "auth.leeway"},
		"gateway":               {strings.Replace(minimal, `"https://ward.test" }`, `"https://ward.test", gateway_secrets = ["c2hvcnQ="] }`, 1), "auth.gateway_secrets[0]"},
		"delivery":              {minimal + "delivery = { max_attempts = 0 }\n", "delivery"},
		"connections":           {strings.Replace(minimal, `"postgres://bell@localhost/bell" }`, `"postgres://x/y", max_open_conns = 4 }`, 1), "database.max_open_conns"},
		"webhooks":              {minimal + `webhooks = { lifetime = "-1s" }` + "\n", "webhooks"},
		"events host":           {minimal + `nats = { url = "nats" }` + "\nevents = { enabled = true }\n", "nats.url"},
		"till host":             {minimal + `nats = { url = "nats" }` + "\ntill = { enabled = true }\n", "nats.url"},
		"coffer host":           {minimal + `nats = { url = "nats" }` + "\ncoffer = { enabled = true }\n", "nats.url"},
		"ward host":             {minimal + `nats = { url = "nats" }` + "\nward = { events = { enabled = true } }\n", "nats.url"},
		"events prefix":         {minimal + `events = { enabled = true, subject_prefix = "a.*" }` + "\n", "events.subject_prefix"},
		"events stream":         {minimal + `events = { enabled = true, stream = "a.b" }` + "\n", "events.stream"},
		"till prefix":           {minimal + `till = { enabled = true, subject_prefix = "a.>" }` + "\n", "till.subject_prefix"},
		"till stream":           {minimal + `till = { enabled = true, stream = "" }` + "\n", "till.stream"},
		"till group":            {minimal + `till = { enabled = true, group = "a b" }` + "\n", "till.group"},
		"till events":           {minimal + `till = { enabled = true, events = ["payment.failed"] }` + "\n", "till.events[0]"},
		"till concurrency":      {minimal + `till = { enabled = true, concurrency = 0 }` + "\n", "till.concurrency"},
		"coffer prefix":         {minimal + `coffer = { enabled = true, subject_prefix = "" }` + "\n", "coffer.subject_prefix"},
		"coffer stream":         {minimal + `coffer = { enabled = true, stream = "a.b" }` + "\n", "coffer.stream"},
		"coffer group":          {minimal + `coffer = { enabled = true, group = "*" }` + "\n", "coffer.group"},
		"coffer at once":        {minimal + `coffer = { enabled = true, concurrency = 0 }` + "\n", "coffer.concurrency"},
		"lark console":          {minimal + `ward = { address = "w:1" }` + "\nlark = { enabled = true }\n", "lark.enabled"},
		"lark ward":             {minimal + `console = { app = "c" }` + "\nlark = { enabled = true }\n", "lark.enabled"},
		"murmur stream":         {minimal + `murmur = { enabled = true, stream = "a.b" }` + "\n", "murmur.stream"},
		"murmur roles":          {minimal + `murmur = { roles = [""] }` + "\n", "murmur.roles"},
		"murmur page":           {minimal + `murmur = { enabled = true, url = "javascript:x" }` + "\n", "murmur.url"},
		"murmur at once":        {minimal + `murmur = { enabled = true, concurrency = 0 }` + "\n", "murmur.concurrency"},
		"coffer checks":         {minimal + `coffer = { check_every = "0s" }` + "\n", "coffer.check_every"},
		"ward stream":           {minimal + `ward = { events = { enabled = true, stream = "a b" } }` + "\n", "ward.events.stream"},
		"ward group":            {minimal + `ward = { events = { enabled = true, group = "" } }` + "\n", "ward.events.group"},
		"ward path":             {minimal + `ward = { webhook = { path = "hooks" } }` + "\n", "ward.webhook.path"},
		"ward one path":         {minimal + `ward = { texts = { secrets = ["whsec_MDEyMzQ1Njc4OWFiY2RlZg=="] }, webhook = { path = "/hooks/ward/sms", secrets = ["whsec_MDEyMzQ1Njc4OWFiY2RlZg=="] } }` + "\n", "ward.webhook.path"},
		"ward secret":           {minimal + `ward = { webhook = { secrets = ["x"] } }` + "\n", "ward.webhook.secrets[0]"},
		"ward app secret":       {minimal + `ward = { webhook = { app_secrets = { shop = ["x"] } } }` + "\n", "ward.webhook.app_secrets.shop[0]"},
		"ward no listener":      {minimal + `ward = { webhook = { secrets = ["whsec_MDEyMzQ1Njc4OWFiY2RlZg=="] } }` + "\n" + `internal = { disabled = true }` + "\n", "ward.webhook"},
		"events":                {minimal + "events = { enabled = true, concurrency = 0 }\n", "events"},
		"audit retention":       {minimal + `retention = { audit = "0s" }` + "\n", "retention"},
		"console app":           {minimal + `console = { app = "a/b" }` + "\n", "console.app"},
		"console off":           {minimal + `console = { cors_origins = ["https://c.example.com"] }` + "\n", "console.app"},
		"console role":          {minimal + `console = { app = "c", viewer_roles = [" "] }` + "\n", "console.viewer_roles[0]"},
		"console no roles":      {minimal + `console = { app = "c", admin_roles = [], viewer_roles = [] }` + "\n", "console.admin_roles"},
		"console any":           {minimal + `console = { app = "c", cors_origins = ["*"] }` + "\n", "console.cors_origins[0]"},
		"console wildcard":      {minimal + `console = { app = "c", cors_origins = ["https://*.example.com"] }` + "\n", "console.cors_origins[0]"},
		"console path":          {minimal + `console = { app = "c", cors_origins = ["https://c.example.com/"] }` + "\n", "console.cors_origins[0]"},
		"console null":          {minimal + `console = { app = "c", cors_origins = ["null"] }` + "\n", "console.cors_origins[0]"},
		"console case":          {minimal + `console = { app = "c", cors_origins = ["https://C.example.com"] }` + "\n", "console.cors_origins[0]"},
		"retention":             {minimal + `retention = { every = "-1s" }` + "\n", "retention"},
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
