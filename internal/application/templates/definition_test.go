package templates_test

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
)

func sound() templates.Definition {
	return templates.Definition{
		Category: "orders", Channels: []notify.Channel{notify.Push, notify.WeChat},
		Fallback: map[notify.Channel]notify.Channel{notify.Push: notify.Email},
		WeChat:   templates.WeChatTemplate{Template: "T", Params: map[string]string{"thing1": "order"}},
		Texts: map[string]map[notify.Channel]templates.Text{
			"en": {notify.Push: {Title: "Order {order}"}, notify.Email: {Subject: "S", Text: "T {order}", HTML: "<b>{order}</b>"}},
			"zh": {notify.Push: {Title: "订单 {order}"}},
		},
	}
}

func TestCompile(t *testing.T) {
	files := load(t, templates.Options{Categories: []templates.Category{{Name: "orders"}}, Templates: []templates.Template{shipped}})
	r, problems := files.Compile("order.shipped", sound())
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	if got, err := r.Render(r.Locale("zh-CN"), r.Template, notify.Push, map[string]string{"order": "1"}); err != nil || got.Title != "订单 1" {
		t.Errorf("%+v %v", got, err)
	}
	// It words what it does not have in the default locale, and takes nothing
	// from the file's template of the same name.
	if got, err := r.Render("zh", r.Template, notify.Email, map[string]string{"order": "<1>"}); err != nil || got.Text != "T <1>" || got.HTML != "<b>&lt;1&gt;</b>" {
		t.Errorf("%+v %v", got, err)
	}
	if _, err := r.Render("en", r.Template, notify.SMS, map[string]string{"order": "1"}); !errors.Is(err, templates.ErrNoText) {
		t.Errorf("the file's text: %v", err)
	}
	if _, ok := r.Set.Template(templates.WardCode.Name); ok {
		t.Error("another template")
	}

	for name, c := range map[string]struct {
		change func(*templates.Definition)
		want   string
	}{
		"category":        {func(d *templates.Definition) { d.Category = "none" }, `category "none"`},
		"channels":        {func(d *templates.Definition) { d.Channels = nil }, "needs channels"},
		"loop":            {func(d *templates.Definition) { d.Fallback[notify.Email] = notify.Push }, "loop"},
		"wechat":          {func(d *templates.Definition) { d.WeChat.Template = "" }, "wechat.template"},
		"default locale":  {func(d *templates.Definition) { delete(d.Texts, "en") }, "the default locale lacks order.shipped.push.title"},
		"fallback's text": {func(d *templates.Definition) { delete(d.Texts["en"], notify.Email) }, "lacks order.shipped.email.subject"},
		"locale":          {func(d *templates.Definition) { d.Texts["not a tag"] = nil }, "not a language tag"},
		"locale twice":    {func(d *templates.Definition) { d.Texts["ZH"] = d.Texts["zh"] }, "worded twice"},
		"part":            {func(d *templates.Definition) { d.Texts["en"][notify.Push] = templates.Text{Title: "x", Subject: "y"} }, "push has no subject"},
		"syntax":          {func(d *templates.Definition) { d.Texts["zh"][notify.Push] = templates.Text{Title: "{order"} }, "zh"},
	} {
		d := sound()
		c.change(&d)
		_, problems := files.Compile("order.shipped", d)
		if !slices.ContainsFunc(problems, func(err error) bool { return strings.Contains(err.Error(), c.want) }) {
			t.Errorf("%s: %v", name, problems)
		}
	}
	if _, err := files.At(t.Context(), "shop", "order.shipped", 1); !errors.Is(err, notify.ErrUnknownTemplate) {
		t.Errorf("a version of the file's template: %v", err)
	}
}

// TestDefinitions checks that the templates of the configuration, as the
// console shows them, compile again and say the same.
func TestDefinitions(t *testing.T) {
	s, err := templates.Load(templates.Options{
		Categories: []templates.Category{{Name: "orders"}},
		Templates: []templates.Template{{Name: "order.shipped", Category: "orders", Channels: []notify.Channel{notify.Email, notify.Push},
			Fallback: map[notify.Channel]notify.Channel{notify.Push: notify.SMS}, SMS: templates.SMSTemplate{Template: "SMS_1", Params: []string{"order"}}}},
	}, fstest.MapFS{
		"en.toml":    {Data: []byte("[order.shipped]\nemail = { subject = \"S {order}\", text = \"T\", html = \"<b>{order}</b>\" }\npush = { title = \"P\" }\nsms = { text = \"X\" }\n")},
		"zh-CN.json": {Data: []byte(`{"order.shipped": {"push": {"title": "推送", "body": {"one": "a", "other": "b"}}}}`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	all := s.Definitions()
	if len(all) != 33 {
		t.Errorf("%d templates", len(all))
	}
	d := all["order.shipped"]
	if x := d.Texts["en"][notify.Email]; x != (templates.Text{Subject: "S {order}", Text: "T", HTML: "<b>{order}</b>"}) {
		t.Errorf("email: %+v", x)
	}
	// Plural forms are left out.
	if x := d.Texts["zh-CN"][notify.Push]; x != (templates.Text{Title: "推送"}) {
		t.Errorf("push: %+v", x)
	}
	for name, d := range all {
		r, problems := s.Compile(name, d)
		if len(problems) > 0 {
			t.Errorf("%s: %v", name, problems)
			continue
		}
		configured, _ := s.Template(name)
		data := map[string]string{}
		for _, k := range []string{"order", "app", "code", "minutes", "amount", "currency", "description", "payment", "plan", "url", "next_attempt", "trial_end", "action", "credential", "expires", "kind", "subject", "text"} {
			data[k] = "<" + k + ">"
		}
		for _, c := range r.Reachable(r.Template) {
			want, err1 := s.Render("en", configured, c, maps.Clone(data))
			got, err2 := r.Render("en", r.Template, c, maps.Clone(data))
			if want != got || err1 != nil || err2 != nil {
				t.Errorf("%s by %s: %+v %v, want %+v %v", name, c, got, err2, want, err1)
			}
		}
	}
	if c := s.Categories(); len(c) != 5 || c[0].Name != "approvals" || c[1].Name != "billing" || c[3].Name != "reports" || !c[4].Required {
		t.Errorf("categories: %+v", c)
	}
}
