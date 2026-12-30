// Package templates words notifications: it holds templates, those built into
// bell and those of apps, with their texts in glot's locales, and renders a
// template's parts for a channel in the recipient's language.
package templates

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io/fs"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/codec/toml"
	"github.com/luminyra/glot"
)

// Template is a kind of notification that backends send by name.
type Template struct {
	// Name is how Send names it, such as order.shipped. Its texts are the
	// keys under it in the locale files: <name>.<channel>.<part>.
	Name string `toml:"name"`
	// Category groups templates for users' opt-outs, such as orders.
	Category string `toml:"category"`
	// Channels are those it goes to unless Send names others.
	Channels []notify.Channel `toml:"channels"`
	// Fallback names the channel to try when one does not reach the
	// recipient: skipped, failed or expired. push: sms texts users without
	// a device.
	Fallback map[notify.Channel]notify.Channel `toml:"fallback"`
	// SMS names the provider's approved template, for Alibaba Cloud and
	// Tencent Cloud, and the data keys of its parameters, in its order.
	SMS SMSTemplate `toml:"sms"`
	// WeChat names the Official Account's template of the wechat channel.
	WeChat WeChatTemplate `toml:"wechat"`
}

// WeChatTemplate is a message template of a WeChat Official Account, which
// words the message itself: bell sends only the values of its keywords.
type WeChatTemplate struct {
	// Template is the template's ID in the account.
	Template string `toml:"template"`
	// Params are the data keys whose values fill the template, by keyword,
	// such as thing1.
	Params map[string]string `toml:"params"`
	// URL is the data key of the page that the message opens. Empty, or
	// without a value, opens none.
	URL string `toml:"url"`
}

// SMSTemplate is a text template approved by an SMS provider.
type SMSTemplate struct {
	// Template is the provider's template code or ID.
	Template string `toml:"template"`
	// Params are the data keys whose values fill the template, in its order.
	Params []string `toml:"params"`
}

// Category is a group of templates.
type Category struct {
	Name string `toml:"name"`
	// Required categories, such as sign-in codes and security notices,
	// ignore users' opt-outs and quiet hours.
	Required bool `toml:"required"`
}

// The parts of each channel's text, the first of each required.
var parts = map[notify.Channel][]string{
	notify.Email:    {"subject", "text"},
	notify.SMS:      {"text"},
	notify.Push:     {"title", "body"},
	notify.Inbox:    {"title", "body"},
	notify.Webhook:  {"title", "body"},
	notify.WeCom:    {"text"},
	notify.DingTalk: {"text"},
	notify.Feishu:   {"text"},
}

var keyword = regexp.MustCompile(`^[a-z][a-z_]*[0-9]*$`)

// The built-in templates, which word ward's texts, till's billing notices
// and coffer's approvals, and their texts in English and Simplified Chinese.
var (
	//go:embed builtin
	builtin embed.FS

	// WardCode words a one-time code that ward asks bell to text.
	WardCode = Template{Name: notify.WardTextCode, Category: "security", Channels: []notify.Channel{notify.SMS}, SMS: SMSTemplate{Params: []string{"code"}}}
	// WardNotice words ward's notice to a number that an account left.
	WardNotice = Template{Name: "ward.sms.notice", Category: "security", Channels: []notify.Channel{notify.SMS}}
	// WardMailLink, WardMailCode and WardMailNotice carry the mail that ward
	// words itself: data subject and text.
	WardMailLink   = wardMail(notify.WardMailLink)
	WardMailCode   = wardMail(notify.WardMailCode)
	WardMailNotice = wardMail(notify.WardMailNotice)
	// Security is the category of ward's templates.
	Security = Category{Name: "security", Required: true}

	// ChannelTest words the message with which an operator tests a channel.
	// No opt-out or quiet hours hold it back.
	ChannelTest = Template{Name: "bell.test", Category: "security", Channels: []notify.Channel{
		notify.Email, notify.SMS, notify.Push, notify.Inbox, notify.Webhook, notify.WeCom, notify.DingTalk, notify.Feishu,
	}}

	// The notices of till's events, in the billing category, by mail, push
	// and the inbox.
	//
	// TillReceipt words a payment received: data amount, currency,
	// description and payment.
	TillReceipt = billing("till.payment.receipt")
	// TillRefund words a refund made: data amount, currency, description
	// and payment.
	TillRefund = billing("till.refund.succeeded")
	// TillPaymentFailed words an invoice of a subscription that could not
	// be collected: data amount, currency, plan, url (the invoice's page)
	// and next_attempt (a date, or empty when Stripe tries no more).
	TillPaymentFailed = billing("till.invoice.payment_failed")
	// TillTrialEnding words a trial that ends soon: data plan and
	// trial_end, a date.
	TillTrialEnding = billing("till.subscription.trial_ending")
	// TillCanceled words a subscription that ended: data plan.
	TillCanceled = billing("till.subscription.canceled")
	// Billing is the category of the till templates. Users may opt out.
	Billing = Category{Name: "billing"}

	// The notices of coffer's events, in the approvals category, by mail,
	// push and the inbox: data action, effect (read or write), credential,
	// the credential's name, expires, a time in UTC, url, the page in
	// coffer's console, which may be empty, and invocation, its ID.
	//
	// CofferRequested asks someone who may decide for an approval.
	CofferRequested = approvals("coffer.approval.requested")
	// CofferApproved tells whom it is for that it was approved, and until
	// when that holds.
	CofferApproved = approvals("coffer.approval.approved")
	// CofferDenied tells them that it was denied.
	CofferDenied = approvals("coffer.approval.denied")
	// CofferExpired tells them that nobody decided in time.
	CofferExpired = approvals("coffer.approval.expired")
	// CofferUnused tells them that it was approved, and not used in time.
	CofferUnused = approvals("coffer.approval.unused")
	// Approvals is the category of the coffer templates. Users may opt out.
	Approvals = Category{Name: "approvals"}

	// The words that an inbox item of CofferRequested takes once it is
	// settled, with the same data, so that nobody takes it for open.
	CofferTodoApproved   = settled("coffer.todo.approved")
	CofferTodoDenied     = settled("coffer.todo.denied")
	CofferTodoExpired    = settled("coffer.todo.expired")
	CofferTodoSuperseded = settled("coffer.todo.superseded")
	CofferTodoCanceled   = settled("coffer.todo.canceled")
	CofferTodoWithdrawn  = settled("coffer.todo.withdrawn")

	// The notices of reports that users made in lark and murmur, to those who
	// operate them, in the reports category, by mail, push and the inbox: data
	// app, what ward calls the app, kind, one of the service's configuration such
	// as spam, url, the page in its console, which may be empty, and report, its
	// ID.
	//
	// LarkReport tells of messages that a member reported.
	LarkReport = reports("lark.report.created")
	// MurmurPostReport and MurmurCommentReport tell of the first report of a
	// post, and of a comment.
	MurmurPostReport    = reports("murmur.report.post")
	MurmurCommentReport = reports("murmur.report.comment")
	// Reports is the category of these templates. Operators may opt out.
	Reports = Category{Name: "reports"}

	// The words that an inbox item of a report takes once it is settled.
	LarkTodoDismissed   = reported("lark.todo.dismissed")
	LarkTodoUpheld      = reported("lark.todo.upheld")
	LarkTodoWithdrawn   = reported("lark.todo.withdrawn")
	MurmurTodoDismissed = reported("murmur.todo.dismissed")
	MurmurTodoUpheld    = reported("murmur.todo.upheld")
	MurmurTodoCanceled  = reported("murmur.todo.canceled")
	MurmurTodoWithdrawn = reported("murmur.todo.withdrawn")
)

func reports(name string) Template {
	return Template{Name: name, Category: Reports.Name, Channels: []notify.Channel{notify.Email, notify.Push, notify.Inbox}}
}

func reported(name string) Template {
	return Template{Name: name, Category: Reports.Name, Channels: []notify.Channel{notify.Inbox}}
}

func approvals(name string) Template {
	return Template{Name: name, Category: Approvals.Name, Channels: []notify.Channel{notify.Email, notify.Push, notify.Inbox}}
}

func settled(name string) Template {
	return Template{Name: name, Category: Approvals.Name, Channels: []notify.Channel{notify.Inbox}}
}

func billing(name string) Template {
	return Template{Name: name, Category: Billing.Name, Channels: []notify.Channel{notify.Email, notify.Push, notify.Inbox}}
}

func wardMail(name string) Template {
	return Template{Name: name, Category: Security.Name, Channels: []notify.Channel{notify.Email}}
}

// builtins are the built-in templates by name.
func builtins() map[string]Template {
	out := map[string]Template{}
	for _, t := range []Template{
		ChannelTest, WardCode, WardNotice, WardMailLink, WardMailCode, WardMailNotice, TillReceipt, TillRefund, TillPaymentFailed, TillTrialEnding, TillCanceled,
		CofferRequested, CofferApproved, CofferDenied, CofferExpired, CofferUnused,
		CofferTodoApproved, CofferTodoDenied, CofferTodoExpired, CofferTodoSuperseded, CofferTodoCanceled, CofferTodoWithdrawn,
		LarkReport, LarkTodoDismissed, LarkTodoUpheld, LarkTodoWithdrawn,
		MurmurPostReport, MurmurCommentReport, MurmurTodoDismissed, MurmurTodoUpheld, MurmurTodoCanceled, MurmurTodoWithdrawn,
	} {
		out[t.Name] = t
	}
	return out
}

// Set holds the templates and their texts.
type Set struct {
	bundle     *glot.Bundle
	keys       keys
	templates  map[string]Template
	categories map[string]Category
	// base is the locale that Compile takes for the default one; empty is
	// that of the bundle.
	base string
}

// Base is what the templates of an app are written against.
type Base struct {
	// Locale holds every text of a template. Empty is that of the Set.
	Locale string
	// Categories are the app's own, besides the built-in ones. One named as a
	// built-in one replaces it.
	Categories []Category
}

// For returns s for the templates of an app: Compile takes the locale and the
// categories of b. The texts and templates of s stay as they are.
func (s *Set) For(b Base) *Set {
	out := *s
	out.base, out.categories = b.Locale, maps.Clone(s.categories)
	for _, c := range b.Categories {
		out.categories[c.Name] = c
	}
	return &out
}

// Recategorized returns s with the categories of other, for a template that
// was compiled before they changed.
func (s *Set) Recategorized(other *Set) *Set {
	out := *s
	out.categories = other.categories
	return &out
}

// Options configure Load.
type Options struct {
	// Default is the locale that holds every text. Empty is en.
	Default string
	// Templates and Categories are added to the built-in ones. A template or
	// category named as a built-in one replaces it.
	Templates  []Template
	Categories []Category
	// OnMissing receives texts that a language lacks. Nil logs them.
	OnMissing func(glot.Missing)
}

// Load reads the locale files of sources, TOML or JSON, later ones
// overriding earlier ones and the built-in texts, and checks that the
// default locale words every part each template needs.
func Load(opts Options, sources ...fs.FS) (*Set, error) {
	builtinTexts, err := fs.Sub(builtin, "builtin")
	if err != nil {
		return nil, err
	}
	def := opts.Default
	if def == "" {
		def = "en"
	}
	bundle, err := glot.Load(glot.Options{Default: def, Decode: toml.Unmarshal, NoBuiltin: true, OnMissing: opts.OnMissing},
		append([]fs.FS{builtinTexts}, sources...)...)
	if err != nil {
		return nil, err
	}
	index := keys{}
	for _, source := range append([]fs.FS{builtinTexts}, sources...) {
		if err := index.add(source); err != nil {
			return nil, err
		}
	}
	s := &Set{
		bundle:     bundle,
		keys:       index,
		templates:  builtins(),
		categories: map[string]Category{Security.Name: Security, Billing.Name: Billing, Approvals.Name: Approvals, Reports.Name: Reports},
	}
	for _, c := range opts.Categories {
		s.categories[c.Name] = c
	}
	var problems []error
	for _, t := range opts.Templates {
		if notify.WardMail(t.Name) {
			// A fallback or another channel would carry a sign-in link where
			// ward did not send it.
			problems = append(problems, fmt.Errorf("template %q: names with ward.mail. are those of ward's own mail and cannot be configured", t.Name))
			continue
		}
		if base, ok := s.templates[t.Name]; ok && t.SMS.Params == nil {
			t.SMS.Params = base.SMS.Params
		}
		if t.Category == "" {
			t.Category = s.templates[t.Name].Category
		}
		if len(t.Channels) == 0 {
			t.Channels = s.templates[t.Name].Channels
		}
		s.templates[t.Name] = t
	}
	for _, name := range slices.Sorted(maps.Keys(s.templates)) {
		problems = append(problems, s.check(s.templates[name])...)
	}
	if len(problems) > 0 {
		return nil, errors.Join(problems...)
	}
	return s, nil
}

// check reports what is wrong with t: unknown channels or category, and
// texts the default locale lacks.
func (s *Set) check(t Template) []error {
	var problems []error
	bad := func(format string, args ...any) {
		problems = append(problems, fmt.Errorf("template %q: "+format, append([]any{t.Name}, args...)...))
	}
	if t.Name == "" || strings.ContainsAny(t.Name, " \t\n") {
		bad("needs a name without spaces")
	}
	if _, ok := s.categories[t.Category]; !ok {
		bad("category %q is not in categories", t.Category)
	}
	if len(t.Channels) == 0 {
		bad("needs channels")
	}
	fallback := slices.Collect(maps.Keys(t.Fallback))
	for _, c := range append(slices.Clone(t.Channels), fallback...) {
		if !c.Valid() {
			bad("unknown channel %q", c)
		}
	}
	for from, to := range t.Fallback {
		if !to.Valid() || to == from {
			bad("fallback of %s must be another channel", from)
		}
	}
	if chainLoops(t.Fallback) {
		bad("fallbacks loop")
	}
	def := s.Locale()
	for _, c := range s.Reachable(t) {
		if !c.Valid() {
			continue
		}
		if c == notify.WeChat {
			if t.WeChat.Template == "" {
				bad("the wechat channel needs wechat.template")
			}
			for _, name := range slices.Sorted(maps.Keys(t.WeChat.Params)) {
				if !keyword.MatchString(name) || t.WeChat.Params[name] == "" {
					bad("wechat.params: %q must be a keyword such as thing1, with a data key", name)
				}
			}
			continue // the account words its own templates.
		}
		required := parts[c][0]
		if c == notify.Email {
			if !s.has(def, t.Name+".email.subject") {
				bad("the default locale lacks %s.email.subject", t.Name)
			}
			required = "text"
		}
		if c == notify.Webhook {
			continue // a webhook takes the inbox's or push's texts.
		}
		if !s.has(def, t.Name+"."+string(c)+"."+required) {
			bad("the default locale lacks %s.%s.%s", t.Name, c, required)
		}
	}
	return problems
}

func chainLoops(fallback map[notify.Channel]notify.Channel) bool {
	for start, c := range fallback {
		seen := map[notify.Channel]bool{start: true}
		for {
			if seen[c] {
				return true
			}
			seen[c] = true
			next, ok := fallback[c]
			if !ok {
				break
			}
			c = next
		}
	}
	return false
}

// Reachable lists the channels t may use: its own and their fallbacks.
func (s *Set) Reachable(t Template) []notify.Channel {
	out := slices.Clone(t.Channels)
	for _, c := range t.Channels {
		for next, ok := t.Fallback[c]; ok && !slices.Contains(out, next); next, ok = t.Fallback[next] {
			out = append(out, next)
		}
	}
	return out
}

// Template returns the template named name.
func (s *Set) Template(name string) (Template, bool) {
	t, ok := s.templates[name]
	return t, ok
}

// Category returns the category named name.
func (s *Set) Category(name string) Category { return s.categories[name] }

// Locale returns the locale that serves the first of tags that one does,
// such as a user's choice and then the app's default.
func (s *Set) Locale(tags ...string) string { return s.bundle.For(tags...).Language() }

// Content is a template worded for one channel.
type Content struct {
	// Subject and Text are an email's; Text is that of a text or chat
	// message too.
	Subject string
	Text    string
	// HTML is an email's HTML version, when its template has one.
	HTML string
	// Title and Body are a push notification's, an inbox item's and a
	// webhook's.
	Title string
	Body  string
}

// ErrNoText marks a template that has no text for a channel, or whose text
// needs a value that the notification's data lacks.
var ErrNoText = errors.New("templates: no text")

// maxWorded bounds each worded part. Data is bounded and so is a template of
// the database, but one that repeats a placeholder multiplies them.
const maxWorded = 1 << 20

// ErrTooLarge marks a text that the notification's data makes too large.
var ErrTooLarge = errors.New("templates: a text would be larger than 1 MiB")

// Render words template t for channel c in locale, with data.
func (s *Set) Render(locale string, t Template, c notify.Channel, data map[string]string) (Content, error) {
	l := s.bundle.For(locale)
	params := make(map[string]any, len(data))
	for k, v := range data {
		params[k] = v
	}
	if c == notify.WeChat {
		return Content{}, nil
	}
	if c == notify.Webhook {
		// A webhook carries its own words or else the inbox's or push's.
		words := notify.Channel("")
		for _, from := range []notify.Channel{notify.Webhook, notify.Inbox, notify.Push} {
			if s.has(l.Language(), t.Name+"."+string(from)+".title") {
				words = from
				break
			}
		}
		if words == "" {
			return Content{}, nil
		}
		c = words
	}
	get := func(part string, required bool) (string, error) {
		return s.lookup(l, t.Name+"."+string(c)+"."+part, required, params)
	}
	// The HTML version gets the data escaped, so that a value cannot add
	// markup.
	getHTML := func() (string, error) {
		escaped := make(map[string]any, len(data))
		for k, v := range data {
			escaped[k] = html.EscapeString(v)
		}
		return s.lookup(l, t.Name+".email.html", false, escaped)
	}
	var out Content
	var err error
	switch c {
	case notify.Email:
		out.Subject, err = get("subject", true)
		if err == nil {
			out.Text, err = get("text", true)
		}
		if err == nil {
			out.HTML, err = getHTML()
		}
	case notify.SMS:
		out.Text, err = get("text", true)
	case notify.WeCom, notify.DingTalk, notify.Feishu:
		// These read tags for mentions and links in a plain text, which a
		// value must not add.
		for k, v := range data {
			params[k] = chatValue.Replace(v)
		}
		out.Text, err = get("text", true)
	default:
		out.Title, err = get("title", true)
		if err == nil {
			out.Body, err = get("body", false)
		}
	}
	return out, err
}

// chatValue rewrites what would mention someone, as <@id> and <at> do, or
// make a link with other words than its address, as <a> and []() do.
var chatValue = strings.NewReplacer("<", "＜", ">", "＞", "](", "] (")

// lookup returns the text of key in l, or "" for an optional key that
// neither l's locale nor the default has.
func (s *Set) lookup(l *glot.Localizer, key string, required bool, params map[string]any) (string, error) {
	if !required && !s.has(l.Language(), key) {
		return "", nil
	}
	if s.worded(l.Language(), key, params) > maxWorded {
		return "", fmt.Errorf("%w: %s in %s", ErrTooLarge, key, l.Language())
	}
	text, ok := l.Lookup(key, params)
	if !ok {
		return "", fmt.Errorf("%w: %s in %s, or a value it needs", ErrNoText, key, l.Language())
	}
	return text, nil
}

// worded returns the size of the text of key with params, before it is made.
func (s *Set) worded(locale, key string, params map[string]any) int {
	text, ok := s.keys[locale][key]
	if !ok {
		text = s.keys[s.Locale()][key]
	}
	size := len(text)
	for name, v := range params {
		value, _ := v.(string)
		size += strings.Count(text, "{"+name+"}") * len(value)
	}
	return size
}

// has reports whether locale, or the default locale it falls back to, has
// a text for key.
func (s *Set) has(locale, key string) bool {
	if _, ok := s.keys[locale][key]; ok {
		return true
	}
	_, ok := s.keys[s.Locale()][key]
	return ok
}

// keys are the keys of each locale's files, as glot joins them, with their
// texts as written; that of plural forms is empty.
type keys map[string]map[string]string

func (k keys) add(source fs.FS) error {
	entries, err := fs.ReadDir(source, ".")
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || strings.HasPrefix(name, ".") {
			continue
		}
		data, err := fs.ReadFile(source, name)
		if err != nil {
			return err
		}
		var values map[string]any
		decode := toml.Unmarshal
		if path.Ext(name) == ".json" {
			decode = json.Unmarshal
		}
		if err := decode(data, &values); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		tag := strings.TrimSuffix(name, path.Ext(name))
		if k[tag] == nil {
			k[tag] = map[string]string{}
		}
		flatten(k[tag], "", values)
	}
	return nil
}

var plurals = []string{"zero", "one", "two", "few", "many", "other"}

func flatten(into map[string]string, prefix string, values map[string]any) {
	for key, v := range values {
		full := key
		if prefix != "" {
			full = prefix + "." + key
		}
		table, ok := v.(map[string]any)
		if !ok || isPlural(table) {
			text, _ := v.(string)
			into[full] = text
			continue
		}
		flatten(into, full, table)
	}
}

func isPlural(table map[string]any) bool {
	if _, ok := table["other"]; !ok {
		return false
	}
	for k := range table {
		if !slices.Contains(plurals, k) {
			return false
		}
	}
	return true
}
