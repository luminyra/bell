package notifications

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/textproto"
	"strings"
	"time"

	"github.com/luminyra/bell/internal/domain/notify"
)

// The bounds of a mail that ward hands over, above those of ward's own.
const (
	maxWardSubject = 2 << 10
	maxWardText    = 64 << 10
)

// Sealer encrypts and opens text bound to ad, as *safe.Keyring of
// github.com/luminyra/seal does.
type Sealer interface {
	SealStringStrict(plain, ad string) string
	OpenStringStrict(sealed, ad string) (string, error)
}

// WardMail is a mail that ward worded and asks bell to send.
type WardMail struct {
	// ID is ward's, the same each time it asks for the same mail.
	ID string
	// Template is one of notify.WardMailLink, WardMailCode and
	// WardMailNotice.
	Template string
	To       string
	Subject  string
	Text     string
	// ExpireTime is when the link or code stops working, after which the
	// mail is not sent. Only a notice may have none.
	ExpireTime time.Time
}

// sealedKey is the data key of a confidential notification's text, which is
// its subject and text, sealed, with a line feed between them.
const sealedKey = "sealed"

// SendWardMail accepts a mail of ward's and records it under app. A mail
// accepted before is returned with true, whatever became of it. The text of
// a confidential one is stored sealed.
func (s *Service) SendWardMail(ctx context.Context, app string, m WardMail) (notify.Notification, bool, error) {
	d := Draft{
		Recipient: notify.Recipient{Email: m.To}, Template: m.Template, IdempotencyKey: "ward-mail:" + m.ID, ExpireTime: m.ExpireTime,
	}
	confidential := notify.Notification{Template: m.Template}.Confidential()
	switch {
	case m.ID == "":
		return notify.Notification{}, false, notify.Invalid("id", "The mail has no ID.")
	case !notify.WardMail(m.Template):
		return notify.Notification{}, false, notify.Invalid("template", "The template is not one of ward's mail.")
	case confidential && m.ExpireTime.IsZero():
		return notify.Notification{}, false, notify.Invalid("expire_time", "A link or a code needs an expire time.")
	case m.Subject == "" || len(m.Subject) > maxWardSubject || strings.ContainsAny(m.Subject, "\r\n\x00"):
		return notify.Notification{}, false, notify.Invalid("subject", "The subject is missing, too long or not a single line.")
	case m.Text == "" || len(m.Text) > maxWardText || strings.Contains(m.Text, "\x00"):
		return notify.Notification{}, false, notify.Invalid("text", "The text is missing, too long or has NUL characters.")
	}
	if a := s.app(app); a.Unusable || !a.has(notify.Email) {
		// It is set up in the console. ward keeps the mail meanwhile.
		return notify.Notification{}, false, fmt.Errorf("%w: %q", errNoWardApp, app)
	}
	if confidential {
		if s.Sealer == nil {
			return notify.Notification{}, false, errNoSealer
		}
		d.Data = map[string]string{sealedKey: s.Sealer.SealStringStrict(m.Subject+"\n"+m.Text, boundTo(d.IdempotencyKey, m.Template, m.To))}
	} else {
		d.Data = map[string]string{"subject": m.Subject, "text": m.Text}
	}
	sent, err := s.useCases().send.Handle(ctx, SendNotification{App: app, Draft: d, now: s.now(), ward: true})
	if err == nil && !sent.Duplicate {
		s.watchWardMail(ctx)
	}
	return sent.Notification, sent.Duplicate, err
}

// boundTo is what the sealed text of a mail is bound to: it opens only for
// the same mail to the same address, so that whoever can write to the
// database cannot have the link of one user sent to another address.
func boundTo(key, template, address string) string {
	return strings.Join([]string{key, template, address}, "\x00")
}

// WardVolume is how much mail ward usually hands over at most. bell sends
// what is above it all the same, since someone waits for it, and says so in
// the log.
type WardVolume struct {
	// Counter takes one for each mail and reports whether it was within the
	// limit, across replicas.
	Counter interface {
		Allow(ctx context.Context, key string) bool
	}
	Limit  int
	Window time.Duration
}

// watchWardMail counts a mail of ward's, and logs once per window that there
// are more than usual.
func (s *Service) watchWardMail(ctx context.Context) {
	v := s.WardVolume
	if v == nil || v.Counter.Allow(ctx, "") {
		return
	}
	now := s.now()
	if last := s.wardAlert.Load(); last != nil && now.Sub(*last) < v.Window {
		return
	}
	s.wardAlert.Store(&now)
	s.logger().ErrorContext(ctx, "ward sends more mail than ward.mail.alert expects; it is sent all the same",
		slog.Int("limit", v.Limit), slog.Duration("window", v.Window))
}

var (
	errNoSealer  = errors.New("notifications: no key for confidential text")
	errNoWardApp = errors.New("notifications: the app of ward.mail has no email that can be used; set it up in the console")
)

// dataOf returns the data that words n, opened when n is confidential, for a
// delivery to address.
func (s *Service) dataOf(n notify.Notification, address string) (map[string]string, error) {
	if !n.Confidential() {
		return cloneData(n), nil
	}
	if s.Sealer == nil {
		return nil, errNoSealer
	}
	plain, err := s.Sealer.OpenStringStrict(n.Data[sealedKey], boundTo(n.IdempotencyKey, n.Template, address))
	if err != nil {
		return nil, fmt.Errorf("notifications: the text of %s does not open: %w", n.ID, err)
	}
	subject, text, _ := strings.Cut(plain, "\n")
	return map[string]string{"subject": subject, "text": text}, nil
}

// wipe deletes the data of n when it is confidential: nothing more of it is
// sent. It runs in the transaction that ends n.
func (s *Service) wipe(ctx context.Context, n notify.Notification) error {
	if !n.Confidential() {
		return nil
	}
	return s.Store.ClearData(ctx, n.ID)
}

// withoutReply returns err, of a confidential mail, without the words of the
// mail server, which may quote the mail: neither those of a reply nor those
// of an answer that is not one, of which the stage that failed remains.
func withoutReply(err error) error {
	if words, ok := errors.AsType[textproto.ProtocolError](err); ok {
		const instead = "the server's answer is not SMTP"
		if words == "" {
			return errors.New("smtp: " + instead)
		}
		return errors.New(strings.ReplaceAll(err.Error(), words.Error(), instead))
	}
	if reply, ok := errors.AsType[*textproto.Error](err); ok {
		answer := fmt.Errorf("smtp: the server answered %d", reply.Code)
		if errors.Is(err, ErrRefused) {
			return fmt.Errorf("%w: %w", ErrRefused, answer)
		}
		return answer
	}
	return err
}

// withoutCode returns text, what a provider said of n, without the code of a
// text of ward's, which the provider may quote.
func withoutCode(n notify.Notification, text string) string {
	code := n.Data["code"]
	if !n.Secret() || code == "" {
		return text
	}
	return strings.ReplaceAll(text, code, "***")
}

// checkWardTemplate reports a template that only ward's hook may send.
func checkWardTemplate(name string) error {
	if notify.WardMail(name) {
		return notify.Invalid("template", "Only ward sends that template.")
	}
	return nil
}
