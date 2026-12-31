//go:build integration

package catalog_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/luminyra/bell/internal/adapter/persistence"
	"github.com/luminyra/bell/internal/adapter/persistence/migrations"
	"github.com/luminyra/bell/internal/application/catalog"
	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/cask/casktest"
)

// replicas returns n services on one database, each with its own memory.
func replicas(t *testing.T, n int) []*catalog.Service {
	t.Helper()
	files, err := templates.Load(templates.Options{
		Categories: []templates.Category{{Name: "c"}},
		Templates:  []templates.Template{{Name: "t", Category: "c", Channels: []notify.Channel{notify.Inbox}}},
	}, fstest.MapFS{"en.toml": {Data: []byte(`t = { inbox = { title = "file" } }`)}})
	if err != nil {
		t.Fatal(err)
	}
	store := persistence.New(casktest.Open(t, "BELL_TEST_DATABASE_URL", migrations.FS))
	out := make([]*catalog.Service, n)
	for i := range out {
		out[i] = &catalog.Service{Store: store, Builtin: files}
	}
	return out
}

func titled(title string) templates.Definition {
	return templates.Definition{Category: "c", Channels: []notify.Channel{notify.Inbox},
		Texts: map[string]map[notify.Channel]templates.Text{"en": {notify.Inbox: {Title: title}}}}
}

// title returns the words of the template that s gives app now, and its
// version.
func title(t *testing.T, s *catalog.Service, app, name string) (string, int) {
	t.Helper()
	r, err := s.Live(t.Context(), app, name)
	if err != nil {
		t.Fatal(err)
	}
	c, err := r.Render("en", r.Template, notify.Inbox, nil)
	if err != nil {
		t.Fatal(err)
	}
	return c.Title, r.Version
}

func TestLifecycle(t *testing.T) {
	rs := replicas(t, 2)
	s, other := rs[0], rs[1]
	ctx := t.Context()
	expect := func(what, words string, version int) {
		t.Helper()
		for i, r := range rs {
			if w, v := title(t, r, "a", "t"); w != words || v != version {
				t.Errorf("%s: replica %d gives %q of version %d, want %q of %d", what, i, w, v, words, version)
			}
		}
	}
	expect("at first", "file", 0)
	d, err := s.Create(ctx, "a", "t", titled("one"))
	if err != nil || d.Revision != 1 || d.Live != 0 {
		t.Fatalf("%+v %v", d, err)
	}
	if _, err := s.Create(ctx, "a", "t", titled("one")); !errors.Is(err, notify.ErrTemplateExists) {
		t.Errorf("created twice: %v", err)
	}
	expect("a draft", "file", 0)
	if d, err = s.Publish(ctx, "a", "t", 1); err != nil || d.Live != 1 || d.Latest != 1 {
		t.Fatalf("%+v %v", d, err)
	}
	expect("published", "one", 1)
	if w, v := title(t, other, "b", "t"); w != "file" || v != 0 {
		t.Errorf("another app's: %q %d", w, v)
	}
	// Published again, as after a lost answer, it is the same version.
	if d, err = s.Publish(ctx, "a", "t", 1); err != nil || d.Latest != 1 {
		t.Errorf("again: %+v %v", d, err)
	}

	if d, err = other.Update(ctx, "a", "t", 1, titled("two")); err != nil || d.Revision != 2 || d.Live != 1 {
		t.Fatalf("%+v %v", d, err)
	}
	expect("edited", "one", 1)
	if d, err = other.Update(ctx, "a", "t", 1, titled("two")); err != nil || d.Revision != 2 {
		t.Errorf("the same edit again: %+v %v", d, err)
	}
	if _, err := s.Update(ctx, "a", "t", 1, titled("three")); !errors.Is(err, notify.ErrTemplateChanged) {
		t.Errorf("an edit of an old revision: %v", err)
	}
	if _, err := s.Publish(ctx, "a", "t", 1); !errors.Is(err, notify.ErrTemplateChanged) {
		t.Errorf("an old revision published: %v", err)
	}
	if _, err := other.Publish(ctx, "a", "t", 2); err != nil {
		t.Fatal(err)
	}
	expect("the second", "two", 2)

	if d, err = s.Rollback(ctx, "a", "t", 1); err != nil || d.Live != 1 || d.Latest != 2 || d.Revision != 2 {
		t.Fatalf("%+v %v", d, err)
	}
	expect("rolled back", "one", 1)
	if d, err = s.Publish(ctx, "a", "t", 2); err != nil || d.Live != 2 || d.Latest != 2 {
		t.Errorf("a published revision: %+v %v", d, err)
	}
	expect("forward again", "two", 2)
	if _, err = s.Rollback(ctx, "a", "t", 0); err != nil {
		t.Fatal(err)
	}
	expect("withdrawn", "file", 0)
	// What a notification was accepted with stays.
	if r, err := s.At(ctx, "a", "t", 1); err != nil || r.Version != 1 {
		t.Errorf("version 1: %+v %v", r, err)
	}
	for what, err := range map[string]error{
		"no such version":  second(s.Rollback(ctx, "a", "t", 3)),
		"no such template": second(s.Publish(ctx, "a", "none", 1)),
		"another app's":    second(s.Get(ctx, "b", "t")),
		"none live":        second(s.Live(ctx, "a", "none")),
		"version 9":        second(s.Version(ctx, "a", "t", 9)),
		"versions of none": second(s.Versions(ctx, "a", "none", 0, 0)),
	} {
		if !errors.Is(err, notify.ErrUnknownTemplate) {
			t.Errorf("%s: %v", what, err)
		}
	}

	page, err := s.Versions(ctx, "a", "t", 1, 0)
	if err != nil || len(page.Versions) != 1 || page.Versions[0].Number != 2 || page.Next != 2 || page.Versions[0].Content.Texts != nil {
		t.Fatalf("%+v %v", page, err)
	}
	if page, err = s.Versions(ctx, "a", "t", 1, page.Next); err != nil || len(page.Versions) != 1 || page.Versions[0].Number != 1 || page.Next != 0 {
		t.Errorf("%+v %v", page, err)
	}
	if v, err := s.Version(ctx, "a", "t", 1); err != nil || v.Content.Texts["en"][notify.Inbox].Title != "one" || v.Revision != 1 {
		t.Errorf("%+v %v", v, err)
	}
	if _, err := s.Create(ctx, "a", "u", templates.Definition{}); err != nil {
		t.Fatal(err)
	}
	list, err := s.List(ctx, "a", 1, "")
	if err != nil || len(list.Templates) != 1 || list.Next != "t" || list.Templates[0].Content.Category != "c" || list.Templates[0].Content.Texts != nil {
		t.Fatalf("%+v %v", list, err)
	}
	if list, err = s.List(ctx, "a", 0, list.Next); err != nil || len(list.Templates) != 1 || list.Templates[0].Name != "u" || list.Next != "" {
		t.Errorf("%+v %v", list, err)
	}
}

func second[T any](_ T, err error) error { return err }

func TestRefused(t *testing.T) {
	s := replicas(t, 1)[0]
	ctx := t.Context()
	for name, err := range map[string]error{
		"name":     second(s.Create(ctx, "a", "Bad Name", titled("x"))),
		"size":     second(s.Create(ctx, "a", "big", titled(strings.Repeat("x", catalog.MaxContent)))),
		"nul":      second(s.Create(ctx, "a", "nul", titled("a\x00b"))),
		"revision": second(s.Update(ctx, "a", "t", 0, titled("x"))),
		"publish":  second(s.Publish(ctx, "a", "t", 0)),
		"rollback": second(s.Rollback(ctx, "a", "t", -1)),
		"page":     second(s.List(ctx, "a", 101, "")),
		"versions": second(s.Versions(ctx, "a", "t", -1, 0)),
		"preview":  second(s.Preview(ctx, catalog.PreviewTemplate{App: "a", Name: "t", Version: -1})),
		"data":     second(s.Preview(ctx, catalog.PreviewTemplate{App: "a", Name: "t", Data: map[string]string{"x": strings.Repeat("x", 17<<10)}})),
	} {
		if !errors.Is(err, notify.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// An unfit draft is kept, and not published.
	bad := titled("Hello {name")
	bad.Category = "none"
	if _, err := s.Create(ctx, "a", "t", bad); err != nil {
		t.Fatal(err)
	}
	_, err := s.Publish(ctx, "a", "t", 1)
	if !errors.Is(err, notify.ErrInvalid) {
		t.Errorf("published: %v", err)
	}
	if n, err := s.Store.LiveVersion(ctx, "a", "t"); err != nil || n != 0 {
		t.Errorf("live: %d %v", n, err)
	}
	if len(s.Problems("a", "t", bad)) == 0 {
		t.Error("no problems")
	}
}

// TestConcurrentEdits checks that of edits of one revision made at once one
// wins, and that publishing one revision at once makes one version.
func TestConcurrentEdits(t *testing.T) {
	rs := replicas(t, 4)
	ctx := t.Context()
	if _, err := rs[0].Create(ctx, "a", "t", titled("zero")); err != nil {
		t.Fatal(err)
	}
	each := func(f func(i int, s *catalog.Service) error) []error {
		errs := make([]error, len(rs))
		var wg sync.WaitGroup
		for i, s := range rs {
			wg.Go(func() { errs[i] = f(i, s) })
		}
		wg.Wait()
		return errs
	}
	won := 0
	for _, err := range each(func(i int, s *catalog.Service) error {
		return second(s.Update(ctx, "a", "t", 1, titled(string(rune('a'+i)))))
	}) {
		switch {
		case err == nil:
			won++
		case !errors.Is(err, notify.ErrTemplateChanged):
			t.Error(err)
		}
	}
	if won != 1 {
		t.Errorf("%d edits won", won)
	}
	for _, err := range each(func(_ int, s *catalog.Service) error { return second(s.Publish(ctx, "a", "t", 2)) }) {
		if err != nil {
			t.Error(err)
		}
	}
	if d, err := rs[0].Get(ctx, "a", "t"); err != nil || d.Latest != 1 || d.Live != 1 {
		t.Errorf("%+v %v", d, err)
	}
	made := 0
	for _, err := range each(func(_ int, s *catalog.Service) error { return second(s.Create(ctx, "a", "new", titled("x"))) }) {
		if err == nil {
			made++
		} else if !errors.Is(err, notify.ErrTemplateExists) {
			t.Error(err)
		}
	}
	if made != 1 {
		t.Errorf("%d created", made)
	}
}

func TestPreview(t *testing.T) {
	s := replicas(t, 1)[0]
	ctx := t.Context()
	d := templates.Definition{
		Category: "c", Channels: []notify.Channel{notify.Email, notify.SMS, notify.WeChat, notify.Feishu},
		SMS:    templates.SMSTemplate{Template: "SMS_1", Params: []string{"who"}},
		WeChat: templates.WeChatTemplate{Template: "T", Params: map[string]string{"thing1": "who", "thing2": "missing"}},
		Texts: map[string]map[notify.Channel]templates.Text{
			"en":    {notify.Email: {Subject: "Hi {who}", Text: "x", HTML: "<b>{who}</b>"}, notify.SMS: {Text: "Hi {nobody}"}},
			"zh-CN": {notify.Email: {Subject: "你好 {who}"}},
		},
	}
	if _, err := s.Create(ctx, "a", "p", d); err != nil {
		t.Fatal(err)
	}
	p, err := s.Preview(ctx, catalog.PreviewTemplate{App: "a", Name: "p", Locale: "zh", Data: map[string]string{"who": "<Li>"}})
	if err != nil || p.Locale != "zh-CN" || len(p.Channels) != 4 {
		t.Fatalf("%+v %v", p, err)
	}
	if c := p.Channels[0]; c.Content.Subject != "你好 <Li>" || c.Content.Text != "x" || c.Content.HTML != "<b>&lt;Li&gt;</b>" || c.Error != "" {
		t.Errorf("email: %+v", c)
	}
	if c := p.Channels[1]; c.Error == "" || c.Template != "SMS_1" || c.Params["who"] != "<Li>" {
		t.Errorf("sms without a value: %+v", c)
	}
	if c := p.Channels[2]; !strings.Contains(c.Error, "missing") || c.Params["thing1"] != "<Li>" || c.Template != "T" {
		t.Errorf("wechat: %+v", c)
	}
	if len(p.Problems) != 1 || !strings.Contains(p.Problems[0], "feishu.text") {
		t.Errorf("problems: %v", p.Problems)
	}
	// Nothing of it can be read.
	d.Texts["en"][notify.SMS] = templates.Text{Text: "{who"}
	if _, err := s.Update(ctx, "a", "p", 1, d); err != nil {
		t.Fatal(err)
	}
	if p, err := s.Preview(ctx, catalog.PreviewTemplate{App: "a", Name: "p"}); err != nil || len(p.Channels) != 0 || len(p.Problems) == 0 {
		t.Errorf("%+v %v", p, err)
	}
	// A version is previewed as it was published.
	if _, err := s.Create(ctx, "a", "t", titled("one")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Publish(ctx, "a", "t", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(ctx, "a", "t", 1, titled("two")); err != nil {
		t.Fatal(err)
	}
	var got []string
	for v := range 2 {
		p, err := s.Preview(ctx, catalog.PreviewTemplate{App: "a", Name: "t", Version: v})
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, p.Channels[0].Content.Title)
	}
	if !slices.Equal(got, []string{"two", "one"}) {
		t.Errorf("draft and version: %v", got)
	}
	for _, q := range []catalog.PreviewTemplate{{App: "a", Name: "none"}, {App: "a", Name: "t", Version: 5}} {
		if _, err := s.Preview(ctx, q); !errors.Is(err, notify.ErrUnknownTemplate) {
			t.Errorf("%+v: %v", q, err)
		}
	}
}

// TestPreviewBuiltin checks that a built-in template is previewed as it is
// sent, for an app whose default locale it does not word.
func TestPreviewBuiltin(t *testing.T) {
	s := replicas(t, 1)[0]
	s.Base = func(string) templates.Base { return templates.Base{Locale: "ja"} }
	ctx := t.Context()
	preview := func(d templates.Definition) catalog.Preview {
		t.Helper()
		p, err := s.Preview(ctx, catalog.PreviewTemplate{App: "a", Name: "t", Content: &d, Locale: "ja"})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	d := s.Builtin.Definitions()["t"]
	if p := preview(d); len(p.Problems) != 0 || p.Locale != "en" || len(p.Channels) != 1 || p.Channels[0].Content.Title != "file" || p.Channels[0].Error != "" {
		t.Errorf("built in: %+v", p)
	}
	// Changed, or made the app's own, it needs the app's default locale.
	if p := preview(titled("other")); len(p.Problems) == 0 {
		t.Errorf("changed: %+v", p)
	}
	if _, err := s.Create(ctx, "a", "t", d); err != nil {
		t.Fatal(err)
	}
	if p := preview(d); len(p.Problems) == 0 {
		t.Errorf("the app's own: %+v", p)
	}
}

// TestCacheBounded checks that a replica reads a version it dropped again.
func TestCacheBounded(t *testing.T) {
	s := replicas(t, 1)[0]
	ctx := context.WithoutCancel(t.Context())
	if _, err := s.Create(ctx, "a", "t", titled("v1")); err != nil {
		t.Fatal(err)
	}
	const versions = 210
	for i := range versions {
		if i > 0 {
			if _, err := s.Update(ctx, "a", "t", int64(i), titled("v"+strings.Repeat("i", i+1))); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.Publish(ctx, "a", "t", int64(i+1)); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		for v := 1; v <= versions; v++ {
			if r, err := s.At(ctx, "a", "t", v); err != nil || r.Version != v {
				t.Fatalf("version %d: %+v %v", v, r, err)
			}
		}
	}
}

// TestPreviewBounded checks that a short template cannot make a preview,
// which a viewer may ask for, take gigabytes: 60,000 placeholders of a
// 16 KiB value.
func TestPreviewBounded(t *testing.T) {
	s := replicas(t, 1)[0]
	d := templates.Definition{
		Category: "c", Channels: []notify.Channel{notify.SMS, notify.Email},
		Texts: map[string]map[notify.Channel]templates.Text{"en": {
			notify.SMS: {Text: strings.Repeat("{a}", 60_000)}, notify.Email: {Subject: "S", Text: "Hi {a}", HTML: "<b>{a}</b>"},
		}},
	}
	p, err := s.Preview(t.Context(), catalog.PreviewTemplate{App: "a", Name: "p", Content: &d, Data: map[string]string{"a": strings.Repeat("x", 16_000)}})
	if err != nil || len(p.Channels) != 2 {
		t.Fatal(len(p.Channels), err)
	}
	if c := p.Channels[0]; len(c.Content.Text) != 0 || !strings.Contains(c.Error, "1 MiB") {
		t.Errorf("%d bytes, error %q", len(c.Content.Text), c.Error)
	}
	if c := p.Channels[1]; c.Error != "" || len(c.Content.Text) != 16_003 {
		t.Errorf("an ordinary one: %d bytes, error %q", len(c.Content.Text), c.Error)
	}
}
