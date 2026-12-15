package notifications

import (
	"context"
	"errors"
	"time"

	"github.com/luminyra/bell/internal/adapter/sms"
	"github.com/luminyra/bell/internal/domain/notify"
)

// SMSReport records a provider's delivery report of a text of app: sent
// becomes delivered, or failed, which plans the text's fallback. A report
// of a text that is not waiting for one is ignored.
func (s *Service) SMSReport(ctx context.Context, app string, r sms.Report) error {
	d, err := s.Store.SMSByProvider(ctx, app, r.ProviderID)
	if errors.Is(err, notify.ErrNotFound) || r.ProviderID == "" {
		return nil
	}
	if err != nil {
		return err
	}
	n, err := s.Store.Notification(ctx, d.NotificationID)
	if err != nil {
		return err
	}
	if r.Delivered {
		return s.finish(ctx, n, d, notify.Delivered, "", "")
	}
	return s.finish(ctx, n, d, notify.Failed, notify.ReasonUndelivered, r.Code)
}

// PollSMS asks p about up to limit texts of app sent within window that
// wait for their report, and records the reports. It returns how many it
// recorded.
func (s *Service) PollSMS(ctx context.Context, app string, p sms.Poller, window time.Duration, limit int) (int, error) {
	waiting, err := s.Store.SentSMS(ctx, app, s.now().Add(-window), limit)
	if err != nil || len(waiting) == 0 {
		return 0, err
	}
	sent := make([]sms.Sent, len(waiting))
	for i, d := range waiting {
		sent[i] = sms.Sent{ProviderID: d.ProviderID, To: d.Address, Time: d.UpdateTime}
	}
	reports, pollErr := p.Poll(ctx, sent)
	n := 0
	for _, r := range reports {
		if err := s.SMSReport(ctx, app, r); err != nil {
			return n, errors.Join(pollErr, err)
		}
		n++
	}
	return n, pollErr
}
