package hook

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/hail"
)

// maxWardMail bounds the body of a mail of ward's, whose text ward keeps to
// 10,000 characters.
const maxWardMail = 128 << 10

// WardMailer accepts a mail of ward's, as *notifications.Service does.
type WardMailer interface {
	SendWardMail(ctx context.Context, app string, m notifications.WardMail) (notify.Notification, bool, error)
}

// WardMail is the handler of ward's mail.bell.url: ward words each mail, and
// bell sends it through the mail server of one of its apps.
type WardMail struct {
	Mailer WardMailer
	// Secrets are the whsec_ secrets ward signs with, its mail.bell.secret.
	// List the old and the new one while it rotates.
	Secrets []hail.Secret
	// App is the app whose mail server sends the mail, and under which it is
	// recorded.
	App    string
	Now    func() time.Time
	Logger *slog.Logger
}

type wardMail struct {
	Type string `json:"type"`
	Data struct {
		AppID      string    `json:"appId"`
		Template   string    `json:"template"`
		To         string    `json:"to"`
		Subject    string    `json:"subject"`
		Text       string    `json:"text"`
		ExpireTime time.Time `json:"expireTime"`
	} `json:"data"`
}

// wardMailTemplates are the templates by the type of ward's request.
var wardMailTemplates = map[string]string{
	"mail.link": notify.WardMailLink, "mail.code": notify.WardMailCode, "mail.notice": notify.WardMailNotice,
}

// ServeHTTP answers so that ward knows what to do with the mail:
//
//   - 204: bell has it, now or from an earlier request, or it expired. ward
//     is done with it.
//   - 401: ward did not sign it, or signed it more than five minutes ago. ward
//     tries again, since a secret may be rotating or a clock wrong.
//   - 413 and 422: it can never be sent. ward gives up.
//   - 500: it could not be stored. ward tries again.
//
// It logs neither the body nor the recipient.
func (h *WardMail) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx, log := r.Context(), cmp.Or(h.Logger, slog.Default()).With(slog.String("source", "ward"))
	body, err := hail.Verifier{Secrets: h.Secrets, MaxBody: maxWardMail, Now: h.Now}.VerifyRequest(r)
	switch {
	case errors.Is(err, hail.ErrBodyTooLarge):
		log.WarnContext(ctx, "ward mail refused: the body is too large")
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	case unsigned(err):
		log.WarnContext(ctx, "ward mail refused: not signed by ward", slog.Any("error", err), slog.String("remote", r.RemoteAddr))
		w.WriteHeader(http.StatusUnauthorized)
		return
	case err != nil:
		log.WarnContext(ctx, "ward mail refused: the body cannot be read")
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	// From here on the request is ward's own, so that its ID and names may be
	// logged.
	log = log.With(slog.String("id", r.Header.Get(hail.HeaderID)))
	var mail wardMail
	if err := json.Unmarshal(body, &mail); err != nil {
		// The error may quote the body.
		log.ErrorContext(ctx, "ward mail refused: malformed")
		w.WriteHeader(http.StatusUnprocessableEntity)
		return
	}
	d := mail.Data
	log = log.With(slog.String("type", mail.Type), slog.String("app", d.AppID), slog.String("template", d.Template))
	template, ok := wardMailTemplates[mail.Type]
	if !ok {
		log.ErrorContext(ctx, "ward mail refused: unknown type")
		w.WriteHeader(http.StatusUnprocessableEntity)
		return
	}
	if !d.ExpireTime.IsZero() && !d.ExpireTime.After(h.now()) {
		log.WarnContext(ctx, "ward mail dropped: expired")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	n, duplicate, err := h.Mailer.SendWardMail(ctx, h.App, notifications.WardMail{
		ID: r.Header.Get(hail.HeaderID), Template: template, To: d.To, Subject: d.Subject, Text: d.Text, ExpireTime: d.ExpireTime,
	})
	switch {
	case errors.Is(err, notify.ErrInvalid):
		log.ErrorContext(ctx, "ward mail refused: invalid", slog.Any("error", err))
		w.WriteHeader(http.StatusUnprocessableEntity)
	case err != nil:
		log.ErrorContext(ctx, "ward mail not stored", slog.Any("error", err))
		w.WriteHeader(http.StatusInternalServerError)
	default:
		log.InfoContext(ctx, "ward mail accepted", slog.String("notification", n.ID), slog.Bool("duplicate", duplicate))
		w.WriteHeader(http.StatusNoContent)
	}
}

// unsigned reports whether err says that a request does not carry a fresh
// signature of ward's.
func unsigned(err error) bool {
	for _, target := range []error{hail.ErrMissingHeaders, hail.ErrInvalidHeaders, hail.ErrTooOld, hail.ErrTooNew, hail.ErrNoMatch, hail.ErrNoSecret} {
		if errors.Is(err, target) {
			return true
		}
	}
	return false
}

func (h *WardMail) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}
