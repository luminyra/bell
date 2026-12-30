package notifications

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"unicode"

	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/writ"
)

// DeliverNotification is the relay's job of making one attempt at the
// pending delivery ID. It renders and sends outside any transaction, then
// runs the command that records the outcome: [FinishDelivery],
// [AddToInbox], [QueueWebhook], or [RecordAttempt] for a failure that may
// pass, whose error it returns for the relay to try again. A delivery
// that is gone or ended already is left alone. When ward does not answer, the
// delivery of a notification that expires is put off with [Postpone], and
// counts no attempt; and so is any delivery while the settings of its channel
// cannot be used, for up to [MaxWait]. What asks one of the Reviewers for
// something waits without end.
type DeliverNotification struct{ ID string }

type deliverNotification struct{ s *Service }

func (h deliverNotification) Handle(ctx context.Context, c DeliverNotification) (struct{}, error) {
	err := h.deliver(ctx, c.ID)
	if !errors.Is(err, writ.ErrConflict) && !errors.Is(err, notify.ErrNotFound) {
		return struct{}{}, err
	}
	// Someone else ended the delivery while it was made, which the relay's
	// next look finds; or it was deleted, with its user, and there is
	// nothing left to record it in.
	if _, gone := h.s.Store.Delivery(ctx, c.ID); errors.Is(gone, notify.ErrNotFound) {
		h.s.logger().InfoContext(ctx, "a delivery was deleted while it was made; it may have been sent", slog.String("delivery", c.ID))
		return struct{}{}, nil
	}
	return struct{}{}, err
}

func (h deliverNotification) deliver(ctx context.Context, id string) error {
	s := h.s
	d, err := s.Store.Delivery(ctx, id)
	if errors.Is(err, notify.ErrNotFound) {
		return nil
	}
	if err != nil || d.State.Final() {
		return err
	}
	n, err := s.Store.Notification(ctx, d.NotificationID)
	if err != nil {
		return err
	}
	put := d // as it is before this attempt.
	err = h.attempt(ctx, n, &d)
	if put.Attempts == 0 && d.Attempts > 0 {
		put.Attempts = 1 // the limit let it pass, and is not asked twice.
	}
	return s.putOff(ctx, n, &put, err)
}

// attempt makes an attempt at the pending delivery d of n.
func (h deliverNotification) attempt(ctx context.Context, n notify.Notification, d *notify.Delivery) error {
	s := h.s
	finish := func(state notify.DeliveryState, reason, cause string) error {
		who, err := s.fallbackRecipient(ctx, n, d.Channel, state)
		if err != nil {
			return err
		}
		_, err = s.useCases().finish.Handle(ctx, FinishDelivery{Notification: n, Delivery: *d, State: state, Reason: reason, Cause: cause, who: who})
		return err
	}
	if n.Expired(s.now()) {
		return finish(notify.Expired, notify.ReasonExpired, "")
	}
	app := s.app(n.App)
	if app.Unusable {
		return ErrUnusable
	}
	if !app.has(d.Channel) {
		// It was turned off, or the app was, since the delivery was planned.
		return finish(notify.Skipped, notify.ReasonNotConfigured, "")
	}
	if !s.lets(n, d.Channel) {
		return finish(notify.Skipped, notify.ReasonNotAllowed, "")
	}
	// Quiet hours, or attempts that failed, may have held it back while its
	// recipient lost the right to see it.
	if may, err := s.maySee(ctx, Ask{App: n.App, Thread: n.Thread, Organization: n.Organization, User: n.Recipient.UserID}); err != nil {
		return err
	} else if !may {
		return finish(notify.Skipped, notify.ReasonNotAllowed, "")
	}
	recipientKey := d.Address
	if d.Channel.NeedsUser() || recipientKey == "" {
		recipientKey = n.Recipient.UserID
	}
	// ward limits its own mail, and its owner waits for this one.
	if !notify.WardMail(n.Template) && d.Attempts == 0 && s.Limits != nil && !s.Limits.Allow(ctx, n.App, d.Channel, recipientKey) {
		return finish(notify.Throttled, notify.ReasonRateLimited, "")
	}
	t, ok, err := s.template(ctx, n)
	if err != nil {
		return err
	}
	if !ok {
		return finish(notify.Failed, notify.ReasonRefused, "the template is no longer configured")
	}
	retry := func(err error) error {
		err = notSent{d.Channel, err}
		if _, saveErr := s.useCases().recordAttempt.Handle(ctx, RecordAttempt{Delivery: *d, Cause: errors.Unwrap(err).Error()}); saveErr != nil {
			return errors.Join(err, saveErr)
		}
		return err
	}
	data, err := s.dataOf(n, d.Address)
	if err != nil {
		// The key may come back with the configuration.
		d.Attempts++
		return retry(err)
	}
	content, err := t.Render(n.Locale, t.Template, d.Channel, data)
	if err != nil {
		return finish(notify.Failed, notify.ReasonRefused, err.Error())
	}
	d.Attempts++
	switch d.Channel {
	case notify.Inbox:
		_, err := s.useCases().addToInbox.Handle(ctx, AddToInbox{Notification: n, Delivery: *d, Content: content})
		return err
	case notify.Webhook:
		_, err := s.useCases().queueWebhook.Handle(ctx, QueueWebhook{Notification: n, Delivery: *d, Content: content})
		return err
	}
	err = h.send(ctx, n, t.Template, d, content)
	if n.Confidential() {
		err = withoutReply(err)
	}
	if err != nil {
		if text := withoutCode(n, err.Error()); text != err.Error() {
			err = printableError{text, err}
		}
	}
	err = printable(err)
	switch {
	case err == nil:
		return finish(notify.Sent, "", "")
	case errors.Is(err, ErrNoDevices):
		return finish(notify.Skipped, notify.ReasonNoDevices, "")
	case errors.Is(err, ErrRefused):
		return finish(notify.Failed, notify.ReasonRefused, err.Error())
	case s.waits(n, d, err):
		return err // no attempt: ward did not say to which devices, or there is nothing to send with.
	}
	return retry(err)
}

// notSent is a failure to send on a channel that may pass, whose delivery has
// the error Err. Its own text leaves that out: the relay writes it to its
// outbox and to the log, and a provider's words may repeat the address, or
// the token of a device.
type notSent struct {
	Channel notify.Channel
	Err     error
}

func (e notSent) Error() string { return string(e.Channel) + ": not sent; the delivery has the error" }
func (e notSent) Unwrap() error { return e.Err }

// printable returns err, with a space for each control character of its text
// and without what is not UTF-8. It may quote a server, and PostgreSQL would
// refuse to record a NUL.
func printable(err error) error {
	if err == nil {
		return nil
	}
	text := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(err.Error(), ""))
	if text == err.Error() {
		return err
	}
	return printableError{text, err}
}

type printableError struct {
	text string
	err  error
}

func (e printableError) Error() string { return e.text }
func (e printableError) Unwrap() error { return e.err }

// maxProviderID bounds the bytes of a provider's ID of a message.
const maxProviderID = 255

// providerID returns id, or nothing when it is too long or not printable
// ASCII. The message is out: an odd ID must not keep it from being recorded
// as sent, or it would go out again.
func providerID(id string) string {
	if len(id) > maxProviderID || strings.ContainsFunc(id, func(r rune) bool { return r < ' ' || r > '~' }) {
		return ""
	}
	return id
}

// send sends d on its channel and sets its provider ID.
func (h deliverNotification) send(ctx context.Context, n notify.Notification, t templates.Template, d *notify.Delivery, c templates.Content) error {
	s := h.s
	switch d.Channel {
	case notify.Email:
		id, err := s.Senders.Email(ctx, n.App, d.Address, c, d.ID())
		d.ProviderID = providerID(id)
		return err
	case notify.SMS:
		m := SMSMessage{To: d.Address, Text: c.Text, Template: t.SMS.Template}
		for _, name := range t.SMS.Params {
			m.Params = append(m.Params, Param{Name: name, Value: n.Data[name]})
		}
		id, err := s.Senders.SMS(ctx, n.App, m)
		d.ProviderID = providerID(id)
		return err
	}
	if d.Channel.Chat() {
		to := notify.ChatAt(d.Address)
		m := ChatMessage{ID: d.ID(), To: to.ID, Group: to.Group, Text: c.Text}
		if d.Channel == notify.WeChat {
			m.Template, m.URL = t.WeChat.Template, n.Data[t.WeChat.URL]
			for _, name := range slices.Sorted(maps.Keys(t.WeChat.Params)) {
				value, ok := n.Data[t.WeChat.Params[name]]
				if !ok {
					return fmt.Errorf("%w: the data lacks %s, the value of %s", ErrRefused, t.WeChat.Params[name], name)
				}
				m.Params = append(m.Params, Param{Name: name, Value: value})
			}
		}
		id, err := s.Senders.Chat(ctx, n.App, d.Channel, m)
		d.ProviderID = providerID(id)
		return err
	}
	return s.Senders.Push(ctx, n.App, n.Recipient.UserID, c, n)
}
