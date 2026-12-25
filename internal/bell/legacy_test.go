package bell

import (
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/luminyra/bell/internal/adapter/providers"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/hail"
)

const oldApp = `
[[apps]]
id = "shop"
name = "Shop"
keys = ["bk_0123456789abcdef0123456789abcdef"]
`

// moved reads the old configuration text and moves it.
func moved(t *testing.T, text string) ([]movedApp, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "old.toml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := readLegacy(path)
	if err != nil {
		return nil, err
	}
	p, err := providers.New(providers.Options{Allow: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}})
	if err != nil {
		t.Fatal(err)
	}
	return cfg.move(p, "")
}

func TestMove(t *testing.T) {
	first, second := hail.NewSecret().Encode(), hail.NewSecret().Encode()
	apps, err := moved(t, `
limits = [{ channel = "sms", per = "recipient", limit = 5, window = "1h" }]
[http]
addr = "nothing to do with it"
`+oldApp+`
admin_keys = ["bk_admin0123456789abcdef0123456789abcd"]
default_locale = "zh_cn"
sms_countries = ["+86"]
secret_key = "sk_1"
email = { addr = "10.0.0.7:25", security = "none", from = "Shop <a@example.com>" }
sms = { aliyun = { access_key_id = "id", access_key_secret = "topsecret", sign_name = "Shop" } }
push = { ttl = "1h", wns = { tenant_id = "t", client_id = "c", client_secret = "topsecret" } }
webhook = { enabled = true, url = "https://shop.example.com/topsecret", secrets = ["`+first+`", "`+second+`"], events = ["inbox.*"] }
wecom = { enabled = false, groups = { ops = { url = "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=topsecret" } } }
dingtalk = { client_id = "half" }
feishu = {}
[templates]
default_locale = "en"
categories = [{ name = "orders" }]
[[apps]]
id = "blog"
keys = ["bk_ffffffffffffffffffffffffffffffffffff"]
webhook = {}
push = { ttl = "1h" }
`)
	if err != nil {
		t.Fatal(err)
	}
	a, b := apps[0], apps[1]
	if a.ID != "shop" || a.DefaultLocale != "zh-CN" || !a.Enabled || a.wardKey != "sk_1" || len(a.keys) != 2 || !a.keys[1].admin || len(a.Limits) != 1 || len(a.Categories) != 1 {
		t.Errorf("%+v", a.App)
	}
	got := map[notify.Channel]movedChannel{}
	for _, c := range a.channels {
		got[c.channel] = c
	}
	if len(got) != 5 || !got[notify.Email].enabled || got[notify.SMS].plain["countries"] != "+86" || got[notify.SMS].secrets["aliyun.access_key_secret"] != "topsecret" ||
		got[notify.Push].plain["ttl"] != "1h0m0s" || got[notify.Webhook].secrets["previous_secret"] != second || got[notify.WeCom].enabled {
		t.Errorf("channels: %+v", got)
	}
	if len(a.notes) != 1 || !strings.HasPrefix(a.notes[0], "dingtalk") {
		t.Errorf("notes: %q", a.notes)
	}
	if len(b.channels) != 0 || b.DefaultLocale != "en" || len(a.templates) != 0 {
		t.Errorf("%+v, templates %v", b, a.templates)
	}
	var out strings.Builder
	a.describe(&out)
	b.describe(&out)
	for _, want := range []string{`"Shop" is left out`, "1, and 1 that may edit templates", "ward key    yes", "wecom (off)", "ward key    none"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in\n%s", want, &out)
		}
	}
	for _, s := range []string{"topsecret", first, "sk_1", "bk_"} {
		if strings.Contains(out.String(), s) {
			t.Errorf("%q in\n%s", s, &out)
		}
	}
}

func TestMoveErrors(t *testing.T) {
	secret := hail.NewSecret().Encode()
	for name, c := range map[string]struct{ text, want string }{
		"no apps":         {"[http]\naddr = \"x\"\n", "no [[apps]]"},
		"no TOML":         {"apps = \"topsecret", "old.toml"},
		"unknown":         {oldApp + "topsecret_x = 1\n", "topsecret_x"},
		"app id":          {strings.Replace(oldApp, `"shop"`, `"a/b"`, 1), "apps[0].id"},
		"twice":           {oldApp + oldApp, "apps[1].id"},
		"key twice":       {oldApp + strings.Replace(oldApp, `"shop"`, `"blog"`, 1), "apps[1].keys[0]"},
		"short key":       {oldApp + "admin_keys = [\"bk_topsecret\"]\n", "apps[0].admin_keys[0]"},
		"ward key":        {oldApp + "secret_key = \"topsecret\"\n", "apps[0].secret_key"},
		"locale":          {oldApp + "default_locale = \"x y\"\n", "apps[0].default_locale"},
		"limit":           {"limits = [{ channel = \"fax\", per = \"app\", limit = 1, window = \"1s\" }]\n" + oldApp, "limits[0]"},
		"email":           {oldApp + "email = { from = \"topsecret\" }\n", "apps[0].email"},
		"internal":        {oldApp + "email = { addr = \"192.168.0.1:25\", from = \"a@b.c\" }\n", "internal network"},
		"countries":       {oldApp + "sms_countries = [\"86\"]\nsms = { twilio = { account_sid = \"AC1\", password = \"topsecret\", from = \"+15005550006\" } }\n", "countries"},
		"webhook secrets": {oldApp + `webhook = { enabled = true, url = "https://x.example", secrets = ["` + secret + `", "` + secret + `", "` + secret + `"] }` + "\n", "more than two"},
		"wecom":           {oldApp + "wecom = { enabled = true, corp_id = \"x\" }\n", "apps[0].wecom"},
		"category":        {oldApp + "[templates]\ncategories = [{ name = \"A B\" }]\n", "templates.categories"},
		"templates":       {oldApp + "[templates]\ncategories = [{ name = \"c\" }]\nlist = [{ name = \"t\", category = \"c\", channels = [\"inbox\"] }]\n", "t.inbox.title"},
		"texts":           {oldApp + "[templates]\ndir = \"/nowhere/at/all\"\n", "-templates"},
	} {
		_, err := moved(t, c.text)
		if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "topsecret") && name != "unknown" {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestMovePlurals(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "en.toml"), []byte("[order]\ninbox = { title = { one = \"a\", other = \"b\" } }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := moved(t, oldApp+"[templates]\ndir = \""+dir+"\"\ncategories = [{ name = \"c\" }]\nlist = [{ name = \"order\", category = \"c\", channels = [\"inbox\"] }]\n")
	if err == nil || !strings.Contains(err.Error(), "plural") {
		t.Error(err)
	}
}
