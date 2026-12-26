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

// CheckAddress reports whether address is one of c, as an error matching
// notify.ErrInvalid.
func CheckAddress(c notify.Channel, address string) error {
	switch c {
	case notify.Email:
		if !validEmail(address) {
			return notify.Invalid("address", "The email address is invalid.")
		}
	case notify.SMS:
		if !phone.MatchString(address) {
			return notify.Invalid("address", "The phone number must be in E.164 form, such as +8613800138000.")
		}
	case notify.WeCom, notify.DingTalk, notify.Feishu, notify.WeChat:
		if to := notify.ChatAt(address); to.Group == "" && !chatID.MatchString(to.ID) {
			return notify.Invalid("address", "Name a person's ID on the platform, or group: and the name of a group.")
		}
	case notify.Push, notify.Inbox:
		if address == "" || len(address) > MaxUserID {
			return notify.Invalid("address", "Name a user of the app by their ID.")
		}
	}
	return nil
}

// Takes reports whether a can send to address on c, as an error matching
// notify.ErrInvalid: the channel is not set up, or not for people or not for
// that group, or the app sends no texts to the country of the number.
func (a App) Takes(c notify.Channel, address string) error {
	switch {
	case !a.has(c):
		return notify.Invalid("channel", "The app has not set up that channel.")
	case c.Chat() && !a.Chats[c].reaches(notify.ChatAt(address)):
		return notify.Invalid("address", "The app has not set up that channel for people, or has no group robot of that name.")
	case c == notify.SMS && !a.texts(address):
		return notify.Invalid("address", "The app sends no texts to that country.")
	}
	return nil
}

// CheckTest reports what keeps t from being sent, as an error matching
// notify.ErrInvalid: an address that is none of the channel, a channel that
// the template does not go to, or one that the app cannot send to the address.
func (s *Service) CheckTest(t Test) error {
	if err := checkWardTemplate(t.Template.Template.Name); err != nil {
		return err
	}
	if t.Channel != notify.Email && t.Channel != notify.SMS && !t.Channel.Chat() {
		return notify.Invalid("channel", "Tests of a template go by email, SMS and the chat channels.")
	}
	if s.operators(t.App) {
		// It has no templates of its own to test, and its channels are tested
		// with fixed words.
		return notify.Invalid("name", "Operators sign in to this app, which has bell's own templates alone.")
	}
	if err := CheckAddress(t.Channel, t.Address); err != nil {
		return err
	}
	if !slices.Contains(t.Template.Reachable(t.Template.Template), t.Channel) {
		return notify.Invalid("channel", "The template does not go to that channel.")
	}
	if err := s.app(t.App).Takes(t.Channel, t.Address); err != nil {
		return err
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
	content, err := r.Render(r.Locale(t.Locale, s.app(t.App).DefaultLocale), r.Template, t.Channel, cloneData(n))
	if err != nil {
		return "", err
	}
	d := notify.NewDelivery(t.ID, t.ID, t.Channel, s.now())
	d.Address = t.Address
	err = deliverNotification{s}.send(ctx, n, r.Template, &d, content)
	return d.ProviderID, err
}
