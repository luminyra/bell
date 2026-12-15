package bell

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"

	"github.com/luminyra/hail"
)

// Webhook receives what bell posts to an app's webhook, its webhook.url:
// the notifications of the webhook channel, and the events listed in
// webhook.events.
type Webhook struct {
	// Events are told of the events.
	Events
	// Secrets are the whsec_ secrets of the app's webhook.secrets. List the
	// old and the new one while a secret is rotated.
	Secrets []string
	// Logger records the messages that failed. Nil means slog.Default.
	Logger *slog.Logger
}

// maxBody is the largest body accepted.
const maxBody = 1 << 20

// Handler returns the handler of the webhook URL. It answers 401 to a request
// that bell did not sign, 413 to one too large, 500 when a function fails,
// and 204 otherwise, types it does not know included.
func (w Webhook) Handler() (http.Handler, error) {
	if len(w.Secrets) == 0 {
		return nil, errors.New("bell: a webhook needs a secret")
	}
	secrets := make([]hail.Secret, len(w.Secrets))
	for i, s := range w.Secrets {
		secret, err := hail.ParseSecret(s)
		if err != nil {
			return nil, fmt.Errorf("bell: webhook secret %d: %w", i+1, err)
		}
		secrets[i] = secret
	}
	logger := w.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			rw.Header().Set("Allow", http.MethodPost)
			http.Error(rw, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(rw, r.Body, maxBody))
		if err != nil {
			status := http.StatusBadRequest
			if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
				status = http.StatusRequestEntityTooLarge
			}
			http.Error(rw, http.StatusText(status), status)
			return
		}
		if hail.Verify(r.Header, body, secrets...) != nil {
			http.Error(rw, "unauthorized", http.StatusUnauthorized)
			return
		}
		id := r.Header.Get(hail.HeaderID)
		if err := w.Handle(r.Context(), id, body); err != nil {
			logger.ErrorContext(r.Context(), "bell webhook failed", slog.String("id", id), slog.Any("error", err))
			http.Error(rw, "failed", http.StatusInternalServerError)
			return
		}
		rw.WriteHeader(http.StatusNoContent)
	}), nil
}
