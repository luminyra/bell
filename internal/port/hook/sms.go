package hook

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/luminyra/bell/internal/adapter/sms"
	"github.com/luminyra/bell/internal/application/notifications"
)

// Reporter records a delivery report, as *notifications.Service does.
type Reporter interface {
	SMSReport(ctx context.Context, app string, r notifications.SMSReport) error
}

// TwilioReports is the handler of Twilio's status callbacks, at
// POST .../hooks/sms/twilio/{app}.
type TwilioReports struct {
	Reporter Reporter
	// App returns the callback URL of an app and the auth token that signs
	// its reports, and false for one whose Twilio account posts none.
	App    func(id string) (TwilioApp, bool)
	Logger *slog.Logger
}

// TwilioApp is what checks an app's callbacks.
type TwilioApp struct {
	// URL is the status_callback Twilio was given, which it signs.
	URL       string
	AuthToken string
}

// ServeHTTP answers 403 to a callback that is not signed for its app, 500
// when the report could not be recorded, so that Twilio tries again, and
// 204 otherwise.
func (h *TwilioReports) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	app := r.PathValue("app")
	cfg, ok := h.App(app)
	if !ok {
		http.NotFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	report, final, err := sms.TwilioCallback(r, cfg.URL, cfg.AuthToken)
	switch {
	case errors.Is(err, sms.ErrBadSignature):
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	case err != nil:
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if final {
		if err := h.Reporter.SMSReport(r.Context(), app, report); err != nil {
			h.logger().ErrorContext(r.Context(), "sms report not recorded", slog.String("app", app), slog.Any("error", err))
			http.Error(w, "failed", http.StatusInternalServerError)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *TwilioReports) logger() *slog.Logger {
	if h.Logger != nil {
		return h.Logger
	}
	return slog.Default()
}
