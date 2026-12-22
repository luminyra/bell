package notifications

import (
	"context"
	"slices"

	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
)

// Test is a template that an operator sends to one address, once, without a
// notification.
type Test struct {
	// ID identifies the message to the provider.
	ID       string
	App      string
	Template templates.Resolved
	Channel  notify.Channel
	// Address is as a delivery's: an email address, a phone number, an ID on
	// a chat platform, or group: and the name of a group.
	Address string
	Locale  string
	Data    map[string]string
}

// CheckTest reports what keeps t from being sent, as an error matching
// notify.ErrInvalid: an address that is none of the channel, a channel that
// the template does not go to or the app has not set up, or a number whose
// country the app sends no texts to.
func (s *Service) CheckTest(t Test) error {
	switch t.Channel {
	case notify.Email:
		if !validEmail(t.Address) {
			return notify.Invalid("address", "The email address is invalid.")
		}
	case notify.SMS:
		if !phone.MatchString(t.Address) {
			return notify.Invalid("address", "The phone number must be in E.164 form, such as +8613800138000.")
		}
	case notify.WeCom, notify.DingTalk, notify.Feishu, notify.WeChat:
		if to := notify.ChatAt(t.Address); to.Group == "" && !chatID.MatchString(to.ID) {
			return notify.Invalid("address", "Name a person's ID on the platform, or group: and the name of a group.")
		}
	default:
		return notify.Invalid("channel", "Tests go by email, SMS and the chat channels.")
	}
	app := s.Apps[t.App]
	switch {
	case !slices.Contains(t.Template.Reachable(t.Template.Template), t.Channel):
		return notify.Invalid("channel", "The template does not go to that channel.")
	case !app.has(t.Channel):
		return notify.Invalid("channel", "The app has not set up that channel.")
	case t.Channel.Chat() && !app.Chats[t.Channel].reaches(notify.ChatAt(t.Address)):
		return notify.Invalid("address", "The app has not set up that channel for people, or has no group robot of that name.")
	case t.Channel == notify.SMS && !app.texts(t.Address):
		return notify.Invalid("address", "The app sends no texts to that country.")
	}
	return CheckData(t.Data)
}

// SendTest words t and sends it, once, and returns the provider's ID of the
// message. It counts towards the limits of the channel, and one over them is
// notify.ErrRateLimited. It passes CheckTest first.
func (s *Service) SendTest(ctx context.Context, t Test) (string, error) {
	if s.Limits != nil && !s.Limits.Allow(ctx, t.App, t.Channel, t.Address) {
		return "", notify.ErrRateLimited
	}
	n := notify.Notification{ID: t.ID, App: t.App, Template: t.Template.Template.Name, Data: t.Data}
	r := t.Template
	content, err := r.Render(r.Locale(t.Locale, s.Apps[t.App].DefaultLocale), r.Template, t.Channel, cloneData(n))
	if err != nil {
		return "", err
	}
	d := notify.NewDelivery(t.ID, t.ID, t.Channel, s.now())
	d.Address = t.Address
	err = deliverNotification{s}.send(ctx, n, r.Template, &d, content)
	return d.ProviderID, err
}
