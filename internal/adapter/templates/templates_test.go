package templates_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/luminyra/bell/internal/adapter/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/glot"
)

const en = `
order:
  shipped:
    email:
      subject: "Order {order} shipped"
      text: "Your order {order} is on its way with {carrier}."
      html: "<p>Your order <b>{order}</b> is on its way with {carrier}.</p>"
    push:
      title: "Order {order} shipped"
      body: "It is on its way."
    inbox:
      title: "Order {order} shipped"
    sms:
      text: "Order {order} shipped."
promo:
  sale:
    webhook:
      title: "Sale"
      body: "Half off."
ward:
  sms:
    code:
      sms:
        text: "{app} code {code}"
`

const zh = `
order:
  shipped:
    push:
      title: "订单 {order} 已发货"
`

var shipped = templates.Template{
	Name: "order.shipped", Category: "orders",
	Channels: []notify.Channel{notify.Push, notify.Inbox},
	Fallback: map[notify.Channel]notify.Channel{notify.Push: notify.Email, notify.Email: notify.SMS},
}

func load(t *testing.T, opts templates.Options) *templates.Set {
	t.Helper()
	files := fstest.MapFS{"en.yaml": {Data: []byte(en)}, "zh-CN.yaml": {Data: []byte(zh)}, ".hidden": {Data: []byte("x")}, "dir/x.yaml": {Data: []byte("a: b")}}
	opts.OnMissing = func(glot.Missing) {}
	s, err := templates.Load(opts, files)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestLoadAndRender(t *testing.T) {
	s := load(t, templates.Options{
		Categories: []templates.Category{{Name: "orders"}, {Name: "promo"}},
		Templates: []templates.Template{
			shipped,
			{Name: "promo.sale", Category: "promo", Channels: []notify.Channel{notify.Webhook}},
			// A configured built-in keeps what it does not set.
			{Name: templates.WardCode.Name, SMS: templates.SMSTemplate{Template: "SMS_1"}},
		},
	})
	if got := s.Reachable(shipped); !slices.Equal(got, []notify.Channel{notify.Push, notify.Inbox, notify.Email, notify.SMS}) {
		t.Errorf("Reachable: %v", got)
	}
	code, ok := s.Template(templates.WardCode.Name)
	if !ok || code.Category != "security" || !slices.Equal(code.SMS.Params, []string{"code"}) || code.SMS.Template != "SMS_1" || len(code.Channels) != 1 {
		t.Errorf("ward code: %+v", code)
	}
	if _, ok := s.Template("nope"); ok {
		t.Error("an unknown template")
	}
	if !s.Category("security").Required || s.Category("orders").Required {
		t.Error("Category")
	}
	if s.Locale("fr", "zh-CN") != "zh-CN" || s.Locale() != "en" || s.Locale("zh-Hans-CN") != "zh-CN" {
		t.Errorf("Locale: %s %s", s.Locale("fr", "zh-CN"), s.Locale())
	}
	data := map[string]string{"order": "A-1", "carrier": "<script>D&L</script>"}
	for _, c := range []struct {
		locale  string
		channel notify.Channel
		t       templates.Template
		want    templates.Content
	}{
		{"en", notify.Email, shipped, templates.Content{
			Subject: "Order A-1 shipped", Text: "Your order A-1 is on its way with <script>D&L</script>.",
			HTML: "<p>Your order <b>A-1</b> is on its way with &lt;script&gt;D&amp;L&lt;/script&gt;.</p>",
		}},
		{"en", notify.SMS, shipped, templates.Content{Text: "Order A-1 shipped."}},
		{"en", notify.Push, shipped, templates.Content{Title: "Order A-1 shipped", Body: "It is on its way."}},
		{"zh-CN", notify.Push, shipped, templates.Content{Title: "订单 A-1 已发货", Body: "It is on its way."}},
		{"en", notify.Inbox, shipped, templates.Content{Title: "Order A-1 shipped"}},
		// A webhook takes the inbox's words, or its own.
		{"en", notify.Webhook, shipped, templates.Content{Title: "Order A-1 shipped"}},
		{"en", notify.Webhook, templates.Template{Name: "promo.sale"}, templates.Content{Title: "Sale", Body: "Half off."}},
		{"en", notify.Webhook, templates.Template{Name: "none"}, templates.Content{}},
	} {
		got, err := s.Render(c.locale, c.t, c.channel, data)
		if err != nil || got != c.want {
			t.Errorf("%s %s: %+v, %v", c.locale, c.channel, got, err)
		}
	}
	if _, err := s.Render("en", shipped, notify.Email, map[string]string{"order": "A-1"}); !errors.Is(err, templates.ErrNoText) {
		t.Errorf("a missing value: %v", err)
	}
	if _, err := s.Render("en", templates.Template{Name: "none"}, notify.SMS, nil); !errors.Is(err, templates.ErrNoText) {
		t.Errorf("a missing text: %v", err)
	}
	// The built-in texts.
	got, err := s.Render("zh-CN", templates.WardNotice, notify.SMS, map[string]string{"app": "Shop"})
	if err != nil || !strings.Contains(got.Text, "Shop") {
		t.Errorf("ward notice: %+v, %v", got, err)
	}
}

func TestLoadRejects(t *testing.T) {
	for name, c := range map[string]struct {
		opts  templates.Options
		wants string
	}{
		"category": {templates.Options{Templates: []templates.Template{shipped}}, `category "orders"`},
		"name": {templates.Options{Categories: []templates.Category{{Name: "c"}}, Templates: []templates.Template{
			{Name: "a b", Category: "c", Channels: []notify.Channel{notify.Inbox}}}}, "without spaces"},
		"channels": {templates.Options{Categories: []templates.Category{{Name: "c"}}, Templates: []templates.Template{
			{Name: "x", Category: "c"}}}, "needs channels"},
		"channel": {templates.Options{Categories: []templates.Category{{Name: "c"}}, Templates: []templates.Template{
			{Name: "x", Category: "c", Channels: []notify.Channel{"fax"}}}}, `unknown channel "fax"`},
		"fallback": {templates.Options{Categories: []templates.Category{{Name: "c"}}, Templates: []templates.Template{
			{Name: "x", Category: "c", Channels: []notify.Channel{notify.Webhook}, Fallback: map[notify.Channel]notify.Channel{notify.Webhook: notify.Webhook}}}}, "another channel"},
		"loop": {templates.Options{Categories: []templates.Category{{Name: "c"}}, Templates: []templates.Template{
			{Name: "x", Category: "c", Channels: []notify.Channel{notify.Webhook}, Fallback: map[notify.Channel]notify.Channel{notify.Webhook: notify.Inbox, notify.Inbox: notify.Webhook}}}}, "loop"},
		"texts": {templates.Options{Categories: []templates.Category{{Name: "c"}}, Templates: []templates.Template{
			{Name: "x", Category: "c", Channels: []notify.Channel{notify.Email, notify.Push}}}}, "lacks x.email.subject"},
		"default": {templates.Options{Default: "fr"}, `"fr"`},
	} {
		_, err := templates.Load(c.opts, fstest.MapFS{"en.yaml": {Data: []byte(en)}})
		if err == nil || !strings.Contains(err.Error(), c.wants) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := templates.Load(templates.Options{}, fstest.MapFS{"en.yaml": {Data: []byte("a: [")}}); err == nil {
		t.Error("bad YAML loaded")
	}
}
