package notify_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/bell/internal/domain/notify"
)

func TestChannels(t *testing.T) {
	for _, c := range notify.Channels {
		if !c.Valid() {
			t.Errorf("%s is not valid", c)
		}
	}
	if notify.Channel("fax").Valid() {
		t.Error("fax is valid")
	}
	if !notify.Push.Intrusive() || !notify.SMS.Intrusive() || notify.Email.Intrusive() || notify.Inbox.Intrusive() || !notify.WeCom.Intrusive() || !notify.WeChat.Intrusive() {
		t.Error("Intrusive")
	}
	if !notify.Push.NeedsUser() || !notify.Inbox.NeedsUser() || notify.Email.NeedsUser() || notify.Webhook.NeedsUser() {
		t.Error("NeedsUser")
	}
	if notify.Pending.Final() || !notify.Sent.Final() {
		t.Error("Final")
	}
	for s, failing := range map[notify.DeliveryState]bool{
		notify.Failed: true, notify.Skipped: true, notify.Expired: true,
		notify.Sent: false, notify.Delivered: false, notify.Throttled: false, notify.Pending: false,
	} {
		if s.Failing() != failing {
			t.Errorf("%s.Failing() = %v", s, !failing)
		}
	}
}

func TestExpired(t *testing.T) {
	now := time.Now()
	if (notify.Notification{}).Expired(now) {
		t.Error("no expire time expired")
	}
	if !(notify.Notification{ExpireTime: now}).Expired(now) || (notify.Notification{ExpireTime: now.Add(time.Second)}).Expired(now) {
		t.Error("Expired")
	}
}

func TestMask(t *testing.T) {
	for in, want := range map[string]string{
		"alice@example.com":       "a***@example.com",
		"@example.com":            "***@example.com",
		"李雷@example.cn":           "李***@example.cn",
		"+8613800138000":          "+86*******8000",
		"13800138000":             "13*****8000",
		"1234":                    "****",
		"12345678":                "******78",
		"":                        "",
		"group:ops":               "group:ops",
		"ou_7d8a6e6df7621556ce0d": "ou*****************ce0d",
	} {
		if got := notify.Mask(in); got != want {
			t.Errorf("Mask(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestValidate(t *testing.T) {
	ok := []notify.Preferences{
		{},
		{Locale: "zh-CN", TimeZone: "Asia/Shanghai", Quiet: notify.QuietHours{Start: "22:00", End: "07:30"}},
		{OptOuts: []notify.OptOut{{Category: "marketing"}, {Category: "orders", Channel: notify.SMS}}},
	}
	for _, p := range ok {
		if err := p.Validate(); err != nil {
			t.Errorf("%+v: %v", p, err)
		}
	}
	many := make([]notify.OptOut, notify.MaxOptOuts+1)
	for i := range many {
		many[i] = notify.OptOut{Category: "c"}
	}
	bad := map[string]notify.Preferences{
		"locale":      {Locale: "zh CN"},
		"long locale": {Locale: strings.Repeat("a", 36)},
		"zone":        {TimeZone: "Mars/Olympus"},
		"local":       {TimeZone: "Local"},
		"half quiet":  {Quiet: notify.QuietHours{Start: "22:00"}},
		"bad clock":   {Quiet: notify.QuietHours{Start: "25:00", End: "07:00"}},
		"short clock": {Quiet: notify.QuietHours{Start: "7:00", End: "08:00"}},
		"no colon":    {Quiet: notify.QuietHours{Start: "0700", End: "08:00"}},
		"letters":     {Quiet: notify.QuietHours{Start: "aa:00", End: "08:00"}},
		"same":        {Quiet: notify.QuietHours{Start: "08:00", End: "08:00"}},
		"many":        {OptOuts: many},
		"no category": {OptOuts: []notify.OptOut{{Channel: notify.SMS}}},
		"channel":     {OptOuts: []notify.OptOut{{Category: "c", Channel: "fax"}}},
	}
	for name, p := range bad {
		err := p.Validate()
		if !errors.Is(err, notify.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if field, _ := notify.Field.From(err); field == "" {
			t.Errorf("%s: no field in %v", name, err)
		}
	}
}

func TestNormalizeAndOptedOut(t *testing.T) {
	p := notify.Preferences{OptOuts: []notify.OptOut{
		{Category: "orders", Channel: notify.SMS}, {Category: "marketing"}, {Category: "orders", Channel: notify.SMS},
	}}.Normalize()
	if len(p.OptOuts) != 2 || p.OptOuts[0].Category != "marketing" {
		t.Fatalf("Normalize: %+v", p.OptOuts)
	}
	for _, c := range []struct {
		category string
		channel  notify.Channel
		want     bool
	}{
		{"marketing", notify.Email, true},
		{"orders", notify.SMS, true},
		{"orders", notify.Email, false},
		{"security", notify.SMS, false},
	} {
		if p.OptedOut(c.category, c.channel) != c.want {
			t.Errorf("OptedOut(%s, %s) != %v", c.category, c.channel, c.want)
		}
	}
}

func TestQuietUntil(t *testing.T) {
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	at := func(day, h, m int) time.Time { return time.Date(2026, 12, day, h, m, 0, 0, shanghai) }
	overnight := notify.Preferences{TimeZone: "Asia/Shanghai", Quiet: notify.QuietHours{Start: "22:00", End: "07:00"}}
	daytime := notify.Preferences{TimeZone: "Asia/Shanghai", Quiet: notify.QuietHours{Start: "12:00", End: "14:00"}}
	for _, c := range []struct {
		name string
		p    notify.Preferences
		now  time.Time
		want time.Time
	}{
		{"before the night", overnight, at(15, 21, 59), time.Time{}},
		{"late", overnight, at(15, 23, 0), at(16, 7, 0)},
		{"early", overnight, at(16, 3, 0), at(16, 7, 0)},
		{"morning", overnight, at(16, 7, 0), time.Time{}},
		{"lunch", daytime, at(15, 12, 30), at(15, 14, 0)},
		{"after lunch", daytime, at(15, 14, 0), time.Time{}},
		{"none", notify.Preferences{}, at(15, 23, 0), time.Time{}},
		{"utc", notify.Preferences{Quiet: notify.QuietHours{Start: "00:00", End: "06:00"}}, time.Date(2026, 12, 15, 1, 0, 0, 0, time.UTC), time.Date(2026, 12, 15, 6, 0, 0, 0, time.UTC)},
		{"bad zone", notify.Preferences{TimeZone: "Mars/Olympus", Quiet: notify.QuietHours{Start: "00:00", End: "06:00"}}, time.Date(2026, 12, 15, 1, 0, 0, 0, time.UTC), time.Date(2026, 12, 15, 6, 0, 0, 0, time.UTC)},
	} {
		if got := c.p.QuietUntil(c.now.UTC()); !got.Equal(c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestConfidential(t *testing.T) {
	d := notify.Delivery{State: notify.Failed}
	for template, want := range map[string]bool{notify.WardMailLink: true, notify.WardMailCode: true, notify.WardMailNotice: false, "ward.sms.code": false, "order.shipped": false} {
		n := notify.Notification{Template: template, State: notify.NotificationPlanned}
		if n.Confidential() != want || slices.Contains(notify.ConfidentialTemplates, template) != want || d.Resendable(n, time.Now()) == want {
			t.Errorf("%s: confidential %v, resendable %v", template, n.Confidential(), d.Resendable(n, time.Now()))
		}
	}
	for template, want := range map[string]bool{notify.WardMailLink: true, notify.WardMailCode: true, notify.WardTextCode: true, notify.WardMailNotice: false, "ward.sms.notice": false} {
		if n := (notify.Notification{Template: template}); n.Secret() != want {
			t.Errorf("%s: secret %v", template, n.Secret())
		}
	}
	if !notify.WardMail(notify.WardMailNotice) || !notify.WardMail("ward.mail.other") || notify.WardMail("ward.sms.code") {
		t.Error("WardMail")
	}
}
