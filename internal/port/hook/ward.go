// Package hook receives the texts that ward asks to send: point ward's
// sms.url at bell, and bell words each one-time code and notice in the
// user's language and texts it through the app's SMS provider.
package hook

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/hail"
	"github.com/luminyra/resil"
)

// Sender accepts a notification, as *notifications.Service does.
type Sender interface {
	Send(ctx context.Context, app string, d notifications.Draft) (notify.Notification, bool, error)
}

// WardTexts is the handler of ward's sms.url.
type WardTexts struct {
	Sender Sender
	// Secrets are the whsec_ secrets ward signs with, its sms.secret. List
	// the old and the new one while it rotates.
	Secrets []hail.Secret
	// Serves reports whether bell serves an app. A text of another app is
	// acknowledged and dropped.
	Serves func(app string) bool
	Now    func() time.Time
	Logger *slog.Logger
}

type wardText struct {
	Type string `json:"type"`
	Data struct {
		AppID      string    `json:"appId"`
		AppName    string    `json:"appName"`
		To         string    `json:"to"`
		Code       string    `json:"code"`
		Purpose    string    `json:"purpose"`
		Language   string    `json:"language"`
		ExpireTime time.Time `json:"expireTime"`
	} `json:"data"`
}

// Handler returns the handler, a hail.Receiver. It answers 401 to a request
// ward did not sign, 500 when the text could not be stored, so that ward
// tries again, and 204 otherwise: texts of other apps, of unknown types or to
// invalid numbers are logged and dropped, since trying again would not help,
// as are malformed ones and codes without an expireTime. A body that cannot
// be read is 400, or 413 when it is over 64 KiB.
func (h *WardTexts) Handler() http.Handler {
	log := cmp.Or(h.Logger, slog.Default()).With(slog.String("source", "ward"))
	return &hail.Receiver{
		Verifier: hail.Verifier{Secrets: h.Secrets, MaxBody: 64 << 10},
		Handle: func(ctx context.Context, id string, body []byte) error {
			return h.handle(ctx, log.With(slog.String("id", id)), id, body)
		},
		Logger: log,
	}
}

func (h *WardTexts) handle(ctx context.Context, log *slog.Logger, id string, body []byte) error {
	var text wardText
	if err := json.Unmarshal(body, &text); err != nil {
		return resil.Stop(fmt.Errorf("malformed text: %w", err))
	}
	d := text.Data
	draft := notifications.Draft{
		Recipient: notify.Recipient{Phone: d.To}, Channels: []notify.Channel{notify.SMS},
		Data: map[string]string{"app": d.AppName, "purpose": d.Purpose}, IdempotencyKey: "ward:" + id, Locale: d.Language,
	}
	switch text.Type {
	case "sms.code":
		if d.ExpireTime.IsZero() {
			return resil.Stop(errors.New("a code without an expireTime"))
		}
		draft.Template, draft.ExpireTime = templates.WardCode.Name, d.ExpireTime
		draft.Data["code"] = d.Code
		draft.Data["minutes"] = strconv.Itoa(int(math.Ceil(d.ExpireTime.Sub(h.now()).Minutes())))
	case "sms.notice":
		draft.Template = templates.WardNotice.Name
	default:
		log.InfoContext(ctx, "ward text dropped: unknown type", slog.String("type", text.Type))
		return nil
	}
	if !h.Serves(d.AppID) {
		log.WarnContext(ctx, "ward text dropped: bell does not serve the app", slog.String("app", d.AppID))
		return nil
	}
	_, _, err := h.Sender.Send(ctx, d.AppID, draft)
	if errors.Is(err, notify.ErrInvalid) {
		log.WarnContext(ctx, "ward text dropped", slog.Any("error", err))
		return nil
	}
	return err
}

func (h *WardTexts) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}
