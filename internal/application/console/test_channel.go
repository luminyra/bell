package console

import (
	"context"
	"encoding/json"
	"errors"
	"uuid"

	"github.com/luminyra/bell/internal/application/audit"
	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/application/operators"
	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/hail"
)

// TestEvent is the type of the webhook that a test posts.
const TestEvent = "test"

// ChannelTest asks to send one message through the live settings of a channel,
// also while it is turned off.
type ChannelTest struct {
	App     string
	Channel notify.Channel
	// Address is as a delivery's, a user ID for push and the inbox, and empty
	// for a webhook.
	Address string
	Locale  string
	// Template and Params are of the provider's own template, for one that
	// needs it.
	Template string
	Params   []notifications.Param
}

// TestChannel sends one message through a channel, as id, and returns what
// came of it.
func (s *Service) TestChannel(ctx context.Context, id string, r ChannelTest) (TestRecord, error) {
	if r.App != "" && r.App == s.Settings.ConsoleApp && !operators.Uses(r.Channel) {
		return TestRecord{}, notify.Invalid("channel", "Operators sign in to this app, which has no such channel.")
	}
	c, err := s.Settings.Channel(ctx, r.App, r.Channel)
	if err != nil {
		return TestRecord{}, err
	}
	start := StartTest{RequestID: id, App: r.App, Action: audit.TestChannel, Type: audit.Channel, ID: string(r.Channel), Attrs: map[string]any{
		"version": c.Live, "address": notify.Mask(r.Address), "request": id,
	}}
	if start.Digest, err = digest(r); err != nil {
		return TestRecord{}, err
	}
	if err := errors.Join(start.Validate(), notifications.CheckAddress(r.Channel, r.Address), checkParams(r)); err != nil {
		return TestRecord{}, err
	}
	if r.Channel == notify.Inbox {
		if !c.Enabled {
			return TestRecord{}, notify.Invalid("channel", "Turn the inbox on first.")
		}
		return s.test(ctx, start, func(ctx context.Context) (string, error) { return s.toInbox(ctx, id, r) })
	}
	senders, app, err := s.Trials.Trial(c.Version)
	if err != nil {
		return TestRecord{}, notify.Invalid("channel", "The settings of the channel cannot be used: "+Problem(err))
	}
	if err := app.Takes(r.Channel, r.Address); err != nil {
		return TestRecord{}, err
	}
	return s.test(ctx, start, func(ctx context.Context) (string, error) {
		if l := s.Notifications.Limits; l != nil && !l.Allow(ctx, r.App, r.Channel, r.Address) {
			return "", notify.ErrRateLimited
		}
		return s.through(ctx, senders, r)
	})
}

func checkParams(r ChannelTest) error {
	if len(r.Template) > 256 || len(r.Params) > 50 {
		return notify.Invalid("template", "The provider's template takes an ID of up to 256 bytes and up to 50 parameters.")
	}
	for _, p := range r.Params {
		if p.Name == "" || len(p.Name) > 64 || len(p.Value) > 1024 {
			return notify.Invalid("params", "Each parameter needs a name of up to 64 bytes and a value of up to 1024.")
		}
	}
	return nil
}

// words returns the message of a test on c.
func (s *Service) words(ctx context.Context, r ChannelTest) (templates.Content, error) {
	set := s.Catalog.Builtin
	name := s.Settings.Names(ctx, r.App)[r.App]
	return set.Render(set.Locale(r.Locale, s.Catalog.Locale(r.App)), templates.ChannelTest, r.Channel, map[string]string{"app": name})
}

// through sends the message of r through senders.
func (s *Service) through(ctx context.Context, senders notifications.Senders, r ChannelTest) (string, error) {
	var words templates.Content
	if r.Channel != notify.WeChat { // which sends only its own templates.
		var err error
		if words, err = s.words(ctx, r); err != nil {
			return "", err
		}
	}
	id := uuid.NewV7().String()
	switch r.Channel {
	case notify.Email:
		return "", senders.Email(ctx, r.App, r.Address, words, id)
	case notify.SMS:
		return senders.SMS(ctx, r.App, notifications.SMSMessage{To: r.Address, Text: words.Text, Template: r.Template, Params: r.Params})
	case notify.Push:
		return "", senders.Push(ctx, r.App, r.Address, words, notify.Notification{
			ID: id, App: r.App, Template: templates.ChannelTest.Name, Category: templates.ChannelTest.Category,
		})
	case notify.Webhook:
		payload, err := json.Marshal(map[string]any{
			"type": TestEvent, "timestamp": s.now(), "data": map[string]string{"app_id": r.App, "title": words.Title, "body": words.Body},
		})
		if err != nil {
			return "", err
		}
		return "", senders.Webhook(ctx, r.App, hail.Event{ID: id, Tenant: r.App, Type: TestEvent, Payload: payload})
	}
	to := notify.ChatAt(r.Address)
	return senders.Chat(ctx, r.App, r.Channel, notifications.ChatMessage{ID: id, To: to.ID, Group: to.Group, Text: words.Text, Template: r.Template, Params: r.Params})
}

// toInbox puts an item in a user's inbox as any notification would, so that it
// shows up there and in the lists. The inbox has nothing to try out apart.
func (s *Service) toInbox(ctx context.Context, id string, r ChannelTest) (string, error) {
	n, _, err := s.Notifications.Send(ctx, r.App, notifications.Draft{
		Template: templates.ChannelTest.Name, Recipient: notify.Recipient{UserID: r.Address}, Channels: []notify.Channel{notify.Inbox},
		Data: map[string]string{"app": s.Settings.Names(ctx, r.App)[r.App]}, Locale: r.Locale, IdempotencyKey: "test:" + id,
	})
	return n.ID, err
}
