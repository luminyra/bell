package notifications

import (
	"context"
	"errors"
	"time"

	"github.com/luminyra/bell/internal/adapter/sms"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/writ"
)

// RecordSMSReport records a provider's delivery report of a text of App:
// sent becomes delivered, or failed, which plans the text's fallback. A
// report of a text that is not waiting for one is ignored.
type RecordSMSReport struct {
	App    string
	Report sms.Report
}

type recordSMSReport struct{ s *Service }

func (h recordSMSReport) Handle(ctx context.Context, c RecordSMSReport) (struct{}, error) {
	s, r := h.s, c.Report
	if r.ProviderID == "" {
		return struct{}{}, nil
	}
	d, err := s.Store.SMSByProvider(ctx, c.App, r.ProviderID)
	if errors.Is(err, notify.ErrNotFound) {
		return struct{}{}, nil
	}
	if err != nil {
		return struct{}{}, err
	}
	n, err := s.Store.Notification(ctx, d.NotificationID)
	if err != nil {
		return struct{}{}, err
	}
	if r.Delivered {
		return struct{}{}, s.finish(ctx, n, &d, notify.Delivered, "", "")
	}
	return struct{}{}, s.finish(ctx, n, &d, notify.Failed, notify.ReasonUndelivered, r.Code)
}

// SMSReport records a provider's delivery report of a text of app. A report
// that another report of the same text beat is ignored, as one of a text
// no longer waiting.
func (s *Service) SMSReport(ctx context.Context, app string, r sms.Report) error {
	_, err := s.useCases().smsReport.Handle(ctx, RecordSMSReport{App: app, Report: r})
	return ignoreConflict(err)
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

// ignoreConflict returns err unless it is a writ.ErrConflict.
func ignoreConflict(err error) error {
	if errors.Is(err, writ.ErrConflict) {
		return nil
	}
	return err
}
