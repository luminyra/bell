package bell

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/luminyra/bell/internal/application/console"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/hail"
)

func TestConsole(t *testing.T) {
	cfg, err := load(t, minimal, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Off by default, with the roles that a console would need.
	if k := cfg.Console; k.App != "" || !slices.Equal(k.AdminRoles, []string{"bell.admin"}) || !slices.Equal(k.ViewerRoles, []string{"bell.viewer"}) {
		t.Errorf("defaults: %+v", k)
	}
	cfg, err = load(t, minimal+`console = { app = "bell-console", viewer_roles = [], cors_origins = ["https://console.example.com", "http://localhost:5173"] }`+"\n",
		map[string]string{"BELL_CONSOLE_ADMIN_ROLES": "ops"})
	if err != nil || !slices.Equal(cfg.Console.AdminRoles, []string{"ops"}) || len(cfg.Console.ViewerRoles) != 0 || len(cfg.Console.CORSOrigins) != 2 {
		t.Errorf("console: %+v %v", cfg.Console, err)
	}
}

// TestConsoleApps checks what the console shows of an app's channels, and
// that nothing secret is among it.
func TestConsoleApps(t *testing.T) {
	const topsecret = "topsecret"
	hook := hail.NewSecret().Encode()
	cfg, err := load(t, app(`name = "Shop", secret_key = "sk_`+topsecret+`", email = { addr = "m:587", username = "`+topsecret+`", password = "`+topsecret+`", from = "Shop <no-reply@shop.example>" }, `+
		`sms = { aliyun = { access_key_id = "`+topsecret+`", access_key_secret = "`+topsecret+`", sign_name = "Shop" } }, sms_countries = ["+86"], `+
		`webhook = { enabled = true, url = "https://user:`+topsecret+`@hooks.shop.example/`+topsecret+`?key=`+topsecret+`", secrets = ["`+hook+`"] }, `+
		`wecom = { enabled = true, corp_id = "ww1", agent_id = 7, secret = "`+topsecret+`", groups = { ops = { url = "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=`+topsecret+`" } } }, `+
		`dingtalk = { client_id = "ding1", client_secret = "`+topsecret+`" }, feishu = { enabled = true, app_id = "cli_1", app_secret = "`+topsecret+`" }, `+
		`wechat = { enabled = true, app_id = "wx1", app_secret = "`+topsecret+`" }`)+`
ward = { address = "ward:9090" }
limits = [{ channel = "sms", per = "recipient", limit = 5, window = "1h" }]
`, nil)
	if err != nil {
		t.Fatal(err)
	}
	apps := cfg.consoleApps(Options{})
	if len(apps) != 1 || apps[0].Name != "Shop" || apps[0].DefaultLocale != "en" || len(apps[0].Channels) != len(notify.Channels) {
		t.Fatalf("apps: %+v", apps)
	}
	shown := fmt.Sprintf("%+v", apps)
	if strings.Contains(shown, topsecret) || strings.Contains(shown, hook) || strings.Contains(shown, "bk_") {
		t.Errorf("a secret is shown: %s", shown)
	}
	got := map[notify.Channel]string{}
	for _, c := range apps[0].Channels {
		got[c.Channel] = fmt.Sprintln(c.Setup, c.Providers, c.Sender, c.People, c.Groups, c.Countries, len(c.Limits))
	}
	for c, want := range map[notify.Channel]string{
		notify.Email:    fmt.Sprintln(console.On, []string{"smtp"}, "Shop <no-reply@shop.example>", false, "[]", "[]", 0),
		notify.SMS:      fmt.Sprintln(console.On, []string{"aliyun"}, "Shop", false, "[]", "[+86]", 1),
		notify.Push:     fmt.Sprintln(console.Absent, "[]", "", false, "[]", "[]", 0),
		notify.Inbox:    fmt.Sprintln(console.On, "[]", "", false, "[]", "[]", 0),
		notify.Webhook:  fmt.Sprintln(console.On, "[]", "hooks.shop.example", false, "[]", "[]", 0),
		notify.WeCom:    fmt.Sprintln(console.On, "[]", "ww1 / 7", true, "[ops]", "[]", 0),
		notify.DingTalk: fmt.Sprintln(console.Disabled, "[]", "ding1", true, "[]", "[]", 0),
		notify.Feishu:   fmt.Sprintln(console.On, "[]", "cli_1", true, "[]", "[]", 0),
		notify.WeChat:   fmt.Sprintln(console.On, "[]", "wx1", true, "[]", "[]", 0),
	} {
		if got[c] != want {
			t.Errorf("%s: %s, want %s", c, got[c], want)
		}
	}
	// The other providers, and an app without a name.
	for settings, want := range map[string]string{
		`sms = { tencent = { secret_id = "i", secret_key = "k", sdk_app_id = "1", sign_name = "T" } }`: "[tencent] T",
		`sms = { twilio = { account_sid = "AC1", password = "p", from = "+15005550006" } }`:            "[twilio] +15005550006",
	} {
		cfg, err := load(t, app(settings), nil)
		if err != nil {
			t.Fatal(err)
		}
		a := cfg.consoleApps(Options{})[0]
		if s := a.Channels[1]; fmt.Sprint(s.Providers, " ", s.Sender) != want || a.Name != "shop" {
			t.Errorf("%s: %+v %s", settings, s, a.Name)
		}
	}
}
