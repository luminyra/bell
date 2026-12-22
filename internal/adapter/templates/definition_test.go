package templates_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/luminyra/bell/internal/adapter/templates"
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
