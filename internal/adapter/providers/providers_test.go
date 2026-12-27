package providers

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/beam"
	"github.com/luminyra/bell/internal/application/settings"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/conf/stored"
	"github.com/luminyra/dove/smtp"
	"github.com/luminyra/errs"
	"github.com/luminyra/hail"
)

func open(t *testing.T, allow ...netip.Prefix) *Providers {
	t.Helper()
	p, err := New(Options{Allow: allow})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

var (
	secret = hail.NewSecret().Encode()
	mail   = map[string]string{"addr": "smtp.example.com:587", "from": "Shop <a@example.com>"}
	twilio = map[string]string{"twilio.account_sid": "AC1", "twilio.password": "topsecret", "twilio.from": "+15005550006"}
	wecom  = map[string]string{"corp_id": "ww1", "agent_id": "1000002", "secret": "topsecret", "groups.ops.url": "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=topsecret"}
	hook   = map[string]string{"url": "https://shop.example.com/topsecret", "secret": secret, "events": "inbox.*, delivery.finished"}
)

func with(base map[string]string, change ...string) map[string]string {
	out := maps.Clone(base)
	for i := 0; i < len(change); i += 2 {
		out[change[i]] = change[i+1]
	}
	return out
}

func TestOpen(t *testing.T) {
	p := open(t)
	for name, c := range map[string]struct {
		channel notify.Channel
		values  map[string]string
		ok      func(Opened) bool
	}{
		"email":  {notify.Email, mail, func(o Opened) bool { return o.Mailer != nil }},
		"sms":    {notify.SMS, with(twilio, "countries", "+1,+86"), func(o Opened) bool { return o.SMS != nil && o.Poller != nil && len(o.Countries) == 2 }},
		"report": {notify.SMS, with(twilio, "twilio.status_callback", "https://bell.example.com/hooks/sms/twilio/shop"), func(o Opened) bool { return o.Poller == nil && o.CallbackURL != "" && o.CallbackToken == "topsecret" }},
		"push": {notify.Push, map[string]string{"wns.tenant_id": "t", "wns.client_id": "c", "wns.client_secret": "s", "ttl": "1h"}, func(o Opened) bool {
			r, ok := o.Push.(*beam.Router)
			return ok && len(r.Senders) == 1 && o.PushTTL == time.Hour
		}},
		"webhook": {notify.Webhook, with(hook, "previous_secret", secret), func(o Opened) bool {
			return len(o.Endpoint.Secrets) == 2 && o.Endpoint.Accepts("notification") && o.Endpoint.Accepts("inbox.read") && !o.Endpoint.Accepts("other")
		}},
		"inbox": {notify.Inbox, nil, func(Opened) bool { return true }},
		"wecom": {notify.WeCom, wecom, func(o Opened) bool {
			return o.Chat != nil && o.ChatApp.People && slices.Equal(o.ChatApp.Groups, []string{"ops"})
		}},
		"dingtalk": {notify.DingTalk, map[string]string{"groups.on-call.url": "https://oapi.dingtalk.com/robot/send?access_token=t", "groups.on-call.secret": "SEC1"}, func(o Opened) bool { return !o.ChatApp.People && len(o.ChatApp.Groups) == 1 }},
		"feishu":   {notify.Feishu, map[string]string{"app_id": "cli_1", "app_secret": "s"}, func(o Opened) bool { return o.ChatApp.People }},
		"wechat":   {notify.WeChat, map[string]string{"app_id": "wx1", "app_secret": "s"}, func(o Opened) bool { return o.ChatApp.Account == "wx1" }},
	} {
		o, err := p.Open(c.channel, c.values)
		if err != nil || !c.ok(o) {
			t.Errorf("%s: %+v %v", name, o, err)
		}
	}
	if c := (Email{Addr: "m:25", From: "a@b.c"}).smtp(); c.Security != smtp.StartTLS || c.Timeout != 30*time.Second {
		t.Errorf("defaults: %+v", c)
	}
}

// TestCheck checks that what is wrong is named, and that no value is shown.
func TestCheck(t *testing.T) {
	p := open(t)
	for name, c := range map[string]struct {
		channel notify.Channel
		values  map[string]string
		field   string
	}{
		"no channel":       {"fax", nil, "channel"},
		"no server":        {notify.Email, map[string]string{"from": "a@b.c"}, "addr"},
		"no sender":        {notify.Email, map[string]string{"addr": "m.example.com:25"}, "from"},
		"security":         {notify.Email, with(mail, "security", "ssl"), ""},
		"timeout":          {notify.Email, with(mail, "timeout", "topsecret"), "timeout"},
		"unknown":          {notify.Email, with(mail, "x", "topsecret"), "x"},
		"loopback mail":    {notify.Email, with(mail, "addr", "127.0.0.1:25"), "addr"},
		"localhost mail":   {notify.Email, with(mail, "addr", "LocalHost.:25"), "addr"},
		"private mail":     {notify.Email, with(mail, "addr", "192.168.1.2:25"), "addr"},
		"no provider":      {notify.SMS, nil, ""},
		"two providers":    {notify.SMS, with(twilio, "aliyun.sign_name", "x"), ""},
		"countries":        {notify.SMS, with(twilio, "countries", "86"), "countries"},
		"no service":       {notify.Push, map[string]string{"ttl": "1h"}, ""},
		"half a service":   {notify.Push, map[string]string{"fcm.credentials": "topsecret"}, ""},
		"negative":         {notify.Push, map[string]string{"ttl": "-1s"}, "ttl"},
		"webhook url":      {notify.Webhook, with(hook, "url", "ftp://topsecret"), "url"},
		"metadata":         {notify.Webhook, with(hook, "url", "http://169.254.169.254/topsecret"), "url"},
		"IPv6":             {notify.Webhook, with(hook, "url", "http://[::1]/topsecret"), "url"},
		"mapped IPv4":      {notify.Webhook, with(hook, "url", "http://[::ffff:10.0.0.1]/topsecret"), "url"},
		"localhost":        {notify.Webhook, with(hook, "url", "http://x.localhost/topsecret"), "url"},
		"with a password":  {notify.WeCom, with(wecom, "endpoint", "https://x:topsecret@example.com"), ""},
		"webhook secret":   {notify.Webhook, with(hook, "secret", "topsecret"), "secret"},
		"webhook previous": {notify.Webhook, with(hook, "previous_secret", "topsecret"), "previous_secret"},
		"webhook events":   {notify.Webhook, with(hook, "events", "user.created"), "events"},
		"a number":         {notify.WeCom, with(wecom, "agent_id", "topsecret"), "agent_id"},
		"internal API":     {notify.WeCom, with(wecom, "endpoint", "https://10.0.0.1/topsecret"), "endpoint"},
		"internal robot":   {notify.WeCom, with(wecom, "groups.ops.url", "https://10.0.0.1/topsecret"), "groups.ops.url"},
		"plain robot":      {notify.WeCom, with(wecom, "groups.ops.url", "http://example.com/topsecret"), ""},
		"a group's name":   {notify.WeCom, with(wecom, "groups.O P.url", "https://example.com/topsecret"), ""},
		"half an app":      {notify.WeCom, map[string]string{"corp_id": "x"}, ""},
		"half of dingtalk": {notify.DingTalk, map[string]string{"client_id": "x"}, ""},
		"half of feishu":   {notify.Feishu, map[string]string{"app_id": "x"}, ""},
		"half of wechat":   {notify.WeChat, map[string]string{"app_id": "x"}, ""},
		"short IPv4":       {notify.Email, with(mail, "addr", "127.1:25"), "addr"},
		"hex IPv4":         {notify.Webhook, with(hook, "url", "http://0x7f000001/topsecret"), "url"},
		"decimal IPv4":     {notify.Webhook, with(hook, "url", "https://2130706433/topsecret"), "url"},
		"octal IPv4":       {notify.WeCom, with(wecom, "endpoint", "https://0177.0.0.01"), "endpoint"},
		"zero":             {notify.Email, with(mail, "addr", "0:25"), "addr"},
		"hex at the end":   {notify.Email, with(mail, "addr", "10.0.0.0xA.:25"), "addr"},
		"plain SMS API":    {notify.SMS, with(twilio, "twilio.endpoint", "http://api.example.com/topsecret"), ""},
		"callback login":   {notify.SMS, with(twilio, "twilio.status_callback", "https://u:topsecret@bell.example.com/x"), "twilio.status_callback"},
		"FCM type":         {notify.Push, map[string]string{"fcm.credentials": `{"type":"topsecret"}`}, ""},
		"inbox":            {notify.Inbox, map[string]string{"x": "topsecret"}, "x"},
	} {
		err := p.Check(c.channel, c.values)
		field, _ := notify.Field.Outer(err)
		message, ok := errs.Public.Outer(err)
		if !errors.Is(err, notify.ErrInvalid) || !ok || c.field != "" && field != c.field || strings.Contains(err.Error()+message, "topsecret") {
			t.Errorf("%s: %q %q %v", name, field, message, err)
		}
	}
	for _, host := range []string{"smtp.example.com", "mail.0x.example", "3com.com", "163.com", "8.8.8.8", "a1"} {
		if err := p.Check(notify.Email, with(mail, "addr", host+":587")); err != nil {
			t.Errorf("%s: %v", host, err)
		}
	}
	inside := open(t, netip.MustParsePrefix("192.168.0.0/16"))
	if err := inside.Check(notify.Email, with(mail, "addr", "192.168.1.2:25")); err != nil {
		t.Errorf("an allowed network: %v", err)
	}
}

// TestGuard checks that a name of an internal address is refused when it is
// connected to, and that no redirect is followed.
func TestGuard(t *testing.T) {
	asked := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked++
		w.Header().Set("Location", "http://127.0.0.2/")
		w.WriteHeader(http.StatusFound)
	}))
	defer s.Close()
	get := func(p *Providers) (int, error) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, s.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := p.HTTP().Do(req)
		if err != nil {
			return 0, err
		}
		return resp.StatusCode, resp.Body.Close()
	}
	if _, err := get(open(t)); err == nil || asked != 0 {
		t.Errorf("reached: %v", err)
	}
	if code, err := get(open(t, netip.MustParsePrefix("127.0.0.0/8"))); asked != 1 || code != http.StatusFound {
		t.Errorf("allowed: %d times, %d, %v", asked, code, err)
	}
}

func TestNames(t *testing.T) {
	p := open(t)
	for name, want := range map[string][2]bool{
		"email password": {true, true}, "email addr": {false, true}, "email x": {false, false},
		"sms aliyun.access_key_secret": {true, true}, "sms aliyun.sign_name": {false, true}, "sms aliyun": {false, false},
		"push fcm.credentials": {true, true}, "push apns.topic": {false, true},
		"webhook url": {true, true}, "wecom groups.on.call.url": {true, true}, "wecom groups.*.url": {false, false}, "wecom groups.url": {false, false},
	} {
		c, setting, _ := strings.Cut(name, " ")
		if x, known := p.Shape(notify.Channel(c)).Find(setting); x.Secret != want[0] || known != want[1] {
			t.Errorf("%s: %+v %v", name, x, known)
		}
	}
	for name, want := range map[string]string{
		"email password": "addr security", "wecom secret": "endpoint", "feishu app_secret": "accounts_endpoint endpoint", "webhook secret": "", "wecom groups.ops.url": "",
	} {
		c, setting, _ := strings.Cut(name, " ")
		if got := strings.Join(p.SentTo(notify.Channel(c), setting), " "); got != want {
			t.Errorf("%s is sent to %q, want %q", name, got, want)
		}
	}
}

func TestDescribe(t *testing.T) {
	p := open(t)
	describe := func(c notify.Channel, values map[string]string) settings.Summary {
		v := settings.Version{Channel: c, Plain: map[string]string{}, Hints: map[string]string{}}
		for name, value := range values {
			if x, _ := p.Shape(c).Find(name); x.Secret {
				v.Hints[name] = stored.Hint(value)
			} else {
				v.Plain[name] = value
			}
		}
		return p.Describe(v)
	}
	for c, x := range map[notify.Channel]struct {
		values map[string]string
		want   string
	}{
		notify.Email:    {mail, "smtp Shop <a@example.com>"},
		notify.SMS:      {twilio, "twilio +15005550006"},
		notify.Push:     {map[string]string{"apns.topic": "com.shop", "fcm.credentials": "{}"}, "apns fcm com.shop"},
		notify.Webhook:  {hook, "shop.example.com"},
		notify.WeCom:    {wecom, "ww1 / 1000002 ops people"},
		notify.DingTalk: {map[string]string{"groups.ops.url": "https://oapi.dingtalk.com/x"}, "ops"},
		notify.Feishu:   {map[string]string{"app_id": "cli_1", "app_secret": "s"}, "cli_1 people"},
		notify.WeChat:   {map[string]string{"app_id": "wx1"}, "wx1 people"},
		notify.Inbox:    {nil, ""},
	} {
		s := describe(c, x.values)
		parts := append(slices.Clone(s.Providers), s.Sender)
		parts = append(parts, s.Groups...)
		if s.People {
			parts = append(parts, "people")
		}
		if got := strings.TrimSpace(strings.Join(parts, " ")); got != x.want {
			t.Errorf("%s: %q, want %q", c, got, x.want)
		}
	}
}

// TestFlatten checks that what is taken apart opens as the same again.
func TestFlatten(t *testing.T) {
	hidden := base64.StdEncoding.EncodeToString([]byte("x"))
	from := Email{Addr: "m.example.com:25", Security: smtp.ImplicitTLS, Username: "u", Password: hidden, From: "a@b.c", Timeout: time.Minute}
	plain, secrets := stored.Flatten(from)
	if len(secrets) != 1 || secrets["password"] != hidden || plain["timeout"] != "1m0s" || plain["password"] != "" || plain["local_name"] != "" {
		t.Errorf("%v %v", plain, secrets)
	}
	maps.Copy(plain, secrets)
	var to Email
	if err := stored.Fill(&to, plain); err != nil || to != from {
		t.Errorf("%+v %v", to, err)
	}
	for c, values := range map[notify.Channel]map[string]string{notify.SMS: with(twilio, "countries", "+1, +86"), notify.WeCom: wecom, notify.Webhook: hook} {
		cfg := empty(c)
		if err := stored.Fill(cfg, values); err != nil {
			t.Fatal(err)
		}
		var plain, secrets map[string]string
		switch x := cfg.(type) {
		case *SMS:
			plain, secrets = stored.Flatten(*x)
		case *weCom:
			plain, secrets = stored.Flatten(*x)
		case *Webhook:
			plain, secrets = stored.Flatten(*x)
		}
		maps.Copy(plain, secrets)
		if !maps.Equal(plain, values) {
			t.Errorf("%s: %v, want %v", c, plain, values)
		}
	}
}

// Keep the field contract in bell so it can be tested on its own. Point
// BELL_CONSOLE_FORMS at Deck's form definitions to check them directly.
func TestConsoleForms(t *testing.T) {
	path := os.Getenv("BELL_CONSOLE_FORMS")
	if path == "" {
		path = "testdata/channel-settings.json"
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var forms map[string]struct {
		Settings []struct {
			Name       string
			Secret, To bool
		}
	}
	if err := json.Unmarshal(raw, &forms); err != nil {
		t.Fatal(err)
	}
	p := open(t)
	for _, c := range notify.Channels {
		have := map[string]bool{}
		sentTo := map[string]bool{}
		for x := range p.Shape(c).All() {
			have[x.Name] = x.Secret
			if x.Secret {
				for _, name := range p.SentTo(c, x.Name) {
					sentTo[name] = true
				}
			}
		}
		for _, x := range forms["CHANNEL_"+strings.ToUpper(string(c))].Settings {
			secret, ok := have[x.Name]
			if !ok || secret != x.Secret {
				t.Errorf("%s: %s: there is one: %v, a secret: %v", c, x.Name, ok, secret)
			}
			if sentTo[x.Name] != x.To {
				t.Errorf("%s: %s: secrets go there: %v", c, x.Name, sentTo[x.Name])
			}
			delete(have, x.Name)
		}
		for name := range have {
			t.Errorf("%s: no form has %s", c, name)
		}
	}
}
