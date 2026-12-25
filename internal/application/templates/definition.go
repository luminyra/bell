package templates

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/glot"
)

// Definition is a template kept in the database: what a Template says, and
// its texts, which the built-in ones have in locale files.
type Definition struct {
	Category string                            `json:"category,omitempty"`
	Channels []notify.Channel                  `json:"channels,omitempty"`
	Fallback map[notify.Channel]notify.Channel `json:"fallback,omitempty"`
	SMS      SMSTemplate                       `json:"sms,omitzero"`
	WeChat   WeChatTemplate                    `json:"wechat,omitzero"`
	// Texts are the words by locale and channel.
	Texts map[string]map[notify.Channel]Text `json:"texts,omitempty"`
}

// Text is the words of a template for one channel in one locale: its parts,
// each empty when the channel has none or the locale does not word it.
type Text struct {
	Subject string `json:"subject,omitempty"`
	Text    string `json:"text,omitempty"`
	HTML    string `json:"html,omitempty"`
	Title   string `json:"title,omitempty"`
	Body    string `json:"body,omitempty"`
}

// parts returns the parts of t that are not empty.
func (t Text) parts() map[string]string {
	out := map[string]string{"subject": t.Subject, "text": t.Text, "html": t.HTML, "title": t.Title, "body": t.Body}
	maps.DeleteFunc(out, func(_, text string) bool { return text == "" })
	return out
}

// Resolved is a template that words a notification, with the texts of its
// version.
type Resolved struct {
	*Set
	Template Template
	// Version is the published version of a template of the database, 0 for
	// a built-in one.
	Version int
}

// Live returns the template of s named name, or
// notify.ErrUnknownTemplate. With At, it lets a Set serve an app that has no
// templates in the database.
func (s *Set) Live(ctx context.Context, app, name string) (Resolved, error) {
	return s.At(ctx, app, name, 0)
}

// At returns the template of s named name, which has no
// versions but 0.
func (s *Set) At(_ context.Context, _, name string, version int) (Resolved, error) {
	t, ok := s.templates[name]
	if !ok || version != 0 {
		return Resolved{}, notify.ErrUnknownTemplate
	}
	return Resolved{Set: s, Template: t}, nil
}

// Categories returns the categories by name.
func (s *Set) Categories() []Category {
	return slices.SortedFunc(maps.Values(s.categories), func(a, b Category) int { return strings.Compare(a.Name, b.Name) })
}

// Plurals returns the texts of the template named name that have plural
// forms, as <locale>: <key>, which a template of the database cannot have.
func (s *Set) Plurals(name string) []string {
	var out []string
	for locale, texts := range s.keys {
		for key, text := range texts {
			if text == "" && strings.HasPrefix(key, name+".") {
				out = append(out, locale+": "+key)
			}
		}
	}
	slices.Sort(out)
	return out
}

// Definitions returns the templates of s by name, each with its texts as
// their files hold them. Plural forms, which a template of the database
// cannot have, are left out.
func (s *Set) Definitions() map[string]Definition {
	out := map[string]Definition{}
	for name, t := range s.templates {
		d := Definition{Category: t.Category, Channels: t.Channels, Fallback: t.Fallback, SMS: t.SMS, WeChat: t.WeChat, Texts: map[string]map[notify.Channel]Text{}}
		for locale, texts := range s.keys {
			for _, c := range notify.Channels {
				get := func(part string) string { return texts[name+"."+string(c)+"."+part] }
				words := Text{Subject: get("subject"), Text: get("text"), HTML: get("html"), Title: get("title"), Body: get("body")}
				if words == (Text{}) {
					continue
				}
				if d.Texts[locale] == nil {
					d.Texts[locale] = map[notify.Channel]Text{}
				}
				d.Texts[locale][c] = words
			}
		}
		out[name] = d
	}
	return out
}

// Compile returns a Set that holds d alone, as name, with the default locale
// and the categories of s, and what keeps d from being published: what Load
// refuses, and texts that glot cannot read, unknown
// locales and parts that a channel does not have. Words that are not at
// fault can be rendered despite problems elsewhere; when glot can read none
// of them, the Set is nil.
func (s *Set) Compile(name string, d Definition) (Resolved, []error) {
	t := Template{Name: name, Category: d.Category, Channels: d.Channels, Fallback: d.Fallback, SMS: d.SMS, WeChat: d.WeChat}
	var problems []error
	bad := func(format string, args ...any) { problems = append(problems, fmt.Errorf(format, args...)) }

	// The default locale is always there, for a draft that does not word it.
	def := cmp.Or(s.base, s.Locale())
	files := map[string]map[string]string{def: {}}
	for _, tag := range slices.Sorted(maps.Keys(d.Texts)) {
		locale, ok := glot.Canonical(tag)
		if !ok {
			bad("%q is not a language tag such as zh-CN", tag)
			continue
		}
		if len(files[locale]) > 0 {
			bad("%s is worded twice, as %s too", locale, tag)
			continue
		}
		file := map[string]string{}
		for _, c := range slices.Sorted(maps.Keys(d.Texts[tag])) {
			for part, text := range d.Texts[tag][c].parts() {
				if !slices.Contains(parts[c], part) && (c != notify.Email || part != "html") {
					bad("%s: %s has no %s", locale, c, part)
					continue
				}
				file[name+"."+string(c)+"."+part] = text
			}
		}
		files[locale] = file
	}
	index, source := keys{}, localeFiles{}
	for locale, file := range files {
		index[locale] = maps.Clone(file)
		data, err := json.Marshal(file)
		if err != nil {
			return Resolved{}, append(problems, err)
		}
		source[locale+".json"] = data
	}
	bundle, err := glot.Load(glot.Options{Default: def, NoBuiltin: true, OnMissing: func(glot.Missing) {}}, source)
	if err != nil {
		return Resolved{}, append(problems, errors.New(strings.TrimPrefix(err.Error(), "glot: ")))
	}
	set := &Set{bundle: bundle, keys: index, templates: map[string]Template{name: t}, categories: s.categories}
	return Resolved{Set: set, Template: t}, append(problems, set.check(t)...)
}

// localeFiles are locale files in memory, for glot.Load.
type localeFiles map[string][]byte

// Open opens a file; the directory itself is read with ReadDir.
func (f localeFiles) Open(name string) (fs.File, error) {
	data, ok := f[name]
	if !ok {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	return openFile{bytes.NewReader(data), localeFile{name, int64(len(data))}}, nil
}

func (f localeFiles) ReadDir(string) ([]fs.DirEntry, error) {
	var out []fs.DirEntry
	for _, name := range slices.Sorted(maps.Keys(f)) {
		out = append(out, fs.FileInfoToDirEntry(localeFile{name, int64(len(f[name]))}))
	}
	return out, nil
}

type openFile struct {
	*bytes.Reader
	info localeFile
}

func (f openFile) Stat() (fs.FileInfo, error) { return f.info, nil }
func (openFile) Close() error                 { return nil }

// localeFile describes a file of localeFiles.
type localeFile struct {
	name string
	size int64
}

func (f localeFile) Name() string     { return f.name }
func (f localeFile) Size() int64      { return f.size }
func (localeFile) Mode() fs.FileMode  { return 0o444 }
func (localeFile) ModTime() time.Time { return time.Time{} }
func (localeFile) IsDir() bool        { return false }
func (localeFile) Sys() any           { return nil }
