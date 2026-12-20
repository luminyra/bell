package notifications

import (
	"context"
	"errors"
	"fmt"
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

	// who is the recipient that the fallback of an undelivered text
	// needs, looked up before the transaction.
	who *recipient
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
		return struct{}{}, s.finish(ctx, n, &d, notify.Delivered, "", "", nil)
	}
	return struct{}{}, s.finish(ctx, n, &d, notify.Failed, notify.ReasonUndelivered, r.Code, c.who)
}

// SMSReport records a provider's delivery report of a text of app. A report
// that another report of the same text beat is ignored, as one of a text
// no longer waiting.
func (s *Service) SMSReport(ctx context.Context, app string, r sms.Report) error {
	c := RecordSMSReport{App: app, Report: r}
	if r.ProviderID != "" && !r.Delivered {
		d, err := s.Store.SMSByProvider(ctx, app, r.ProviderID)
		if errors.Is(err, notify.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if c.who, err = s.deliveryRecipient(ctx, d.NotificationID, d.Channel, notify.Failed); err != nil {
			return err
		}
	}
	_, err := s.useCases().smsReport.Handle(ctx, c)
	return ignoreConflict(err)
}

// maxPollErrors is how many errors PollSMS returns, joined; it counts the
// rest.
const maxPollErrors = 5

// PollSMS asks p about up to limit texts of app sent within window that
// wait for their report, and records the reports. Each poll goes on from
// the last text the previous poll of app asked about, and starts over
// from the oldest once it reaches the newest, so that texts that never get
// a report do not keep the others from being asked about. A report that is
// not recorded does not stop the others. It returns how many it recorded,
// and the errors of the poll and of the reports it did not record.
func (s *Service) PollSMS(ctx context.Context, app string, p sms.Poller, window time.Duration, limit int) (int, error) {
	s.smsMu.Lock()
	after := s.smsCursors[app]
	s.smsMu.Unlock()
	since := s.now().Add(-window)
	waiting, err := s.Store.SentSMS(ctx, app, since, after, limit)
	if err == nil && len(waiting) == 0 && after != (Cursor{}) {
		waiting, err = s.Store.SentSMS(ctx, app, since, Cursor{}, limit)
	}
	if err != nil {
		return 0, err
	}
	next := Cursor{}
	if len(waiting) >= limit && len(waiting) > 0 {
		last := waiting[len(waiting)-1]
		next = Cursor{Time: last.UpdateTime, ID: last.ID()}
	}
	s.smsMu.Lock()
	if s.smsCursors == nil {
		s.smsCursors = map[string]Cursor{}
	}
	s.smsCursors[app] = next
	s.smsMu.Unlock()
	if len(waiting) == 0 {
		return 0, nil
	}
	sent := make([]sms.Sent, len(waiting))
	for i, d := range waiting {
		sent[i] = sms.Sent{ProviderID: d.ProviderID, To: d.Address, Time: d.UpdateTime}
	}
	reports, pollErr := p.Poll(ctx, sent)
	errs := []error{pollErr}
	n, failed := 0, 0
	for _, r := range reports {
		if err := s.SMSReport(ctx, app, r); err != nil {
			failed++
			if failed <= maxPollErrors {
				errs = append(errs, fmt.Errorf("report of %s: %w", r.ProviderID, err))
			}
			continue
		}
		n++
	}
	if failed > maxPollErrors {
		errs = append(errs, fmt.Errorf("%d more reports not recorded", failed-maxPollErrors))
	}
	return n, errors.Join(errs...)
}

// ignoreConflict returns err unless it is a writ.ErrConflict.
func ignoreConflict(err error) error {
	if errors.Is(err, writ.ErrConflict) {
		return nil
	}
	return err
}
