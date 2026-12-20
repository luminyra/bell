// Package hook receives the texts that ward asks to send: point ward's
// sms.url at bell, and bell words each one-time code and notice in the
// user's language and texts it through the app's SMS provider.
package hook

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/luminyra/bell/internal/adapter/templates"
	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/hail"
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
	// Apps are the apps bell serves. A text of another app is acknowledged
	// and dropped.
	Apps   []string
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

// ServeHTTP answers 401 to a request ward did not sign, 500 when the text
// could not be stored, so that ward tries again, and 204 otherwise: texts of
// other apps, of unknown types or to invalid numbers are logged and dropped,
// since trying again would not help, as are codes without an expireTime. A
// body that cannot be read is 400, or 413 when it is over 64 KiB.
func (h *WardTexts) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
		http.Error(w, http.StatusText(http.StatusRequestEntityTooLarge), http.StatusRequestEntityTooLarge)
		return
	}
	if err != nil {
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
		return
	}
	if len(h.Secrets) == 0 || hail.Verify(r.Header, body, h.Secrets...) != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	id := r.Header.Get(hail.HeaderID)
	log := h.logger().With(slog.String("webhook_id", id))
	var text wardText
	if err := json.Unmarshal(body, &text); err != nil {
		log.WarnContext(r.Context(), "ward text dropped: malformed", slog.Any("error", err))
		w.WriteHeader(http.StatusNoContent)
		return
	}
	d := text.Data
	draft := notifications.Draft{
		Recipient: notify.Recipient{Phone: d.To}, Channels: []notify.Channel{notify.SMS},
		Data: map[string]string{"app": d.AppName, "purpose": d.Purpose}, IdempotencyKey: "ward:" + id, Locale: d.Language,
	}
	switch text.Type {
	case "sms.code":
		if d.ExpireTime.IsZero() {
			log.WarnContext(r.Context(), "ward text dropped: a code without an expireTime")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		draft.Template, draft.ExpireTime = templates.WardCode.Name, d.ExpireTime
		draft.Data["code"] = d.Code
		draft.Data["minutes"] = strconv.Itoa(int(math.Ceil(d.ExpireTime.Sub(h.now()).Minutes())))
	case "sms.notice":
		draft.Template = templates.WardNotice.Name
	default:
		log.InfoContext(r.Context(), "ward text dropped: unknown type", slog.String("type", text.Type))
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if !slices.Contains(h.Apps, d.AppID) {
		log.WarnContext(r.Context(), "ward text dropped: bell does not serve the app", slog.String("app", d.AppID))
		w.WriteHeader(http.StatusNoContent)
		return
	}
	_, _, err = h.Sender.Send(r.Context(), d.AppID, draft)
	switch {
	case errors.Is(err, notify.ErrInvalid):
		log.WarnContext(r.Context(), "ward text dropped", slog.Any("error", err))
	case err != nil:
		log.ErrorContext(r.Context(), "ward text not accepted", slog.Any("error", err))
		http.Error(w, "failed", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *WardTexts) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

func (h *WardTexts) logger() *slog.Logger {
	if h.Logger != nil {
		return h.Logger
	}
	return slog.Default()
}
