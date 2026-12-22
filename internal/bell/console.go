package bell

import (
	"cmp"
	"maps"
	"net/url"
	"slices"
	"strconv"

	"github.com/luminyra/bell/internal/adapter/chat"
	"github.com/luminyra/bell/internal/application/console"
	"github.com/luminyra/bell/internal/domain/notify"
)

// consoleApps returns what the console shows of each app: how its channels
// are set up, without a secret. o may give an app's providers.
func (c *Config) consoleApps(o Options) []console.App {
	var out []console.App
	for _, a := range c.Apps {
		app := console.App{ID: a.ID, Name: cmp.Or(a.Name, a.ID), DefaultLocale: cmp.Or(a.DefaultLocale, c.Templates.DefaultLocale)}
		for _, channel := range notify.Channels {
			x := a.channel(channel, o)
			x.Channel = channel
			for _, l := range c.Limits {
				if l.Channel == channel {
					x.Limits = append(x.Limits, console.Limit{Per: l.Per, Limit: l.Limit, Window: l.Window})
				}
			}
			app.Channels = append(app.Channels, x)
		}
		out = append(out, app)
	}
	return out
}

func (a App) channel(channel notify.Channel, o Options) console.Channel {
	on := func(is bool) console.Setup {
		if is {
			return console.On
		}
		return console.Disabled
	}
	switch channel {
	case notify.Email:
		switch {
		case a.Email != nil:
			return console.Channel{Setup: console.On, Providers: []string{"smtp"}, Sender: a.Email.From}
		case o.Mailers[a.ID] != nil:
			return console.Channel{Setup: console.On}
		}
	case notify.SMS:
		x := console.Channel{Setup: console.On, Countries: a.SMSCountries}
		switch {
		case a.SMS == nil:
			if o.SMS[a.ID] == nil {
				return console.Channel{}
			}
		case a.SMS.Aliyun != nil:
			x.Providers, x.Sender = []string{"aliyun"}, a.SMS.Aliyun.SignName
		case a.SMS.Tencent != nil:
			x.Providers, x.Sender = []string{"tencent"}, a.SMS.Tencent.SignName
		case a.SMS.Twilio != nil:
			x.Providers, x.Sender = []string{"twilio"}, cmp.Or(a.SMS.Twilio.From, a.SMS.Twilio.MessagingServiceSID)
		}
		return x
	case notify.Push:
		x := console.Channel{Setup: console.On}
		for _, p := range []struct {
			name string
			on   bool
		}{{"apns", a.Push.APNs != nil}, {"apns_sandbox", a.Push.APNsSandbox != nil}, {"fcm", a.Push.FCM != nil}, {"wns", a.Push.WNS != nil}} {
			if p.on {
				x.Providers = append(x.Providers, p.name)
			}
		}
		if p := cmp.Or(a.Push.APNs, a.Push.APNsSandbox); p != nil {
			x.Sender = p.Topic
		}
		if len(x.Providers) > 0 || o.Push[a.ID] != nil {
			return x
		}
	case notify.Inbox:
		return console.Channel{Setup: console.On}
	case notify.Webhook:
		if w := a.Webhook; w != nil {
			x := console.Channel{Setup: on(w.Enabled)}
			// The path or the query of the URL may hold a secret.
			if u, err := url.Parse(w.URL); err == nil {
				x.Sender = u.Host
			}
			return x
		}
	case notify.WeCom:
		if w := a.WeCom; w != nil {
			x := chatChannel(on(w.Enabled), w.People(), w.Groups)
			if w.CorpID != "" {
				x.Sender = w.CorpID + " / " + strconv.FormatInt(w.AgentID, 10)
			}
			return x
		}
	case notify.DingTalk:
		if d := a.DingTalk; d != nil {
			x := chatChannel(on(d.Enabled), d.People(), d.Groups)
			x.Sender = d.ClientID
			return x
		}
	case notify.Feishu:
		if f := a.Feishu; f != nil {
			x := chatChannel(on(f.Enabled), f.People(), f.Groups)
			x.Sender = f.AppID
			return x
		}
	case notify.WeChat:
		if w := a.WeChat; w != nil {
			return console.Channel{Setup: on(w.Enabled), People: true, Sender: w.AppID}
		}
	}
	return console.Channel{}
}

func chatChannel(setup console.Setup, people bool, groups map[string]chat.Robot) console.Channel {
	return console.Channel{Setup: setup, People: people, Groups: slices.Sorted(maps.Keys(groups))}
}
