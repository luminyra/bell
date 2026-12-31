package console

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"regexp"
	"strings"
	"syscall"
	"time"
	"uuid"

	"github.com/luminyra/bell/internal/application/audit"
	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/errs"
	"github.com/luminyra/wake"
)

// testTimeout bounds the call to the provider.
const testTimeout = 20 * time.Second

// TestRequest asks to send a template once to an address: a published
// Version, or the draft at Revision when Version is 0.
type TestRequest struct {
	App      string
	Name     string
	Version  int
	Revision int64
	Channel  notify.Channel
	Address  string
	Locale   string
	Data     map[string]string
}

// digest identifies what is asked.
func digest(request any) (string, error) {
	b, err := json.Marshal(request)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), err
}

var requestID = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

func (r TestRequest) start(id string) (StartTest, error) {
	c := StartTest{RequestID: id, App: r.App, Action: audit.TestTemplate, Type: audit.Template, ID: r.Name, Attrs: map[string]any{
		"channel": string(r.Channel), "address": notify.Mask(r.Address), "request": id,
	}}
	if r.Version > 0 {
		c.Attrs["version"] = r.Version
	} else {
		c.Attrs["revision"] = r.Revision
	}
	var err error
	c.Digest, err = digest(r)
	return c, err
}

// StartTest claims a request ID for a test and records that an operator is
// about to send it. A request ID claimed before for the same test returns
// what came of it; one claimed for another is notify.ErrInvalid.
type StartTest struct {
	RequestID string
	App       string
	// Digest identifies what is asked.
	Digest string
	// Action, Type, ID and Attrs are what the audit log says of it.
	Action, Type, ID string
	Attrs            map[string]any
}

// Started is a claimed test, or the earlier one with Duplicate.
type Started struct {
	Test      TestRecord
	Duplicate bool
}

// Validate checks the request ID.
func (c StartTest) Validate() error {
	if !requestID.MatchString(c.RequestID) {
		return notify.Invalid("request_id", "The request ID must be 1 to 64 letters, digits and hyphens.")
	}
	return nil
}

type startTest struct{ s *Service }

func (h startTest) Handle(ctx context.Context, c StartTest) (Started, error) {
	t := TestRecord{App: c.App, RequestID: c.RequestID, Digest: c.Digest, State: TestPending, CreateTime: h.s.now()}
	t, duplicate, err := h.s.Store.ClaimTest(ctx, t)
	switch {
	case err != nil:
		return Started{}, err
	case duplicate && t.Digest != c.Digest:
		return Started{}, notify.Invalid("request_id", "The request ID was used for another test.")
	case duplicate:
		return Started{Test: t, Duplicate: true}, nil
	}
	return Started{Test: t}, h.s.recordTest(ctx, c, wake.Pending, "")
}

// FinishTest records what came of a test, and who sent it.
type FinishTest struct {
	Start StartTest
	Test  TestRecord
	// Reason is why it was not sent, without words of the provider, which
	// may hold the address.
	Reason string
}

type finishTest struct{ s *Service }

func (h finishTest) Handle(ctx context.Context, c FinishTest) (struct{}, error) {
	if err := h.s.Store.FinishTest(ctx, c.Test); err != nil {
		return struct{}{}, err
	}
	outcome := wake.Success
	switch c.Test.State {
	case TestFailed:
		outcome = wake.Failed
	case TestPending:
		outcome = wake.Pending
	}
	return struct{}{}, h.s.recordTest(ctx, c.Start, outcome, c.Reason)
}

func (s *Service) recordTest(ctx context.Context, c StartTest, outcome wake.Outcome, reason string) error {
	return audit.RecordOutcome(ctx, s.Audit, c.App, c.Action, c.Type, c.ID, outcome, reason, c.Attrs)
}

// SendTest sends a template once, as id, and returns what came of it.
func (s *Service) SendTest(ctx context.Context, id string, r TestRequest) (TestRecord, error) {
	start, err := r.start(id)
	if err != nil {
		return TestRecord{}, err
	}
	if err := start.Validate(); err != nil {
		return TestRecord{}, err
	}
	if err := s.serves(ctx, r.App); err != nil {
		return TestRecord{}, err
	}
	template, err := s.Catalog.Compiled(ctx, r.App, r.Name, r.Version, r.Revision)
	if err != nil {
		return TestRecord{}, err
	}
	message := notifications.Test{
		ID: uuid.NewV7().String(), App: r.App, Template: template, Channel: r.Channel, Address: r.Address, Locale: r.Locale, Data: r.Data,
	}
	if err := s.Notifications.CheckTest(message); err != nil {
		return TestRecord{}, err
	}
	return s.test(ctx, start, func(ctx context.Context) (string, error) { return s.Notifications.SendTest(ctx, message) })
}

// test claims start, sends and records what came of it. The call to the
// provider is outside any transaction: the claim commits first, so that a
// repeated or concurrent request sends nothing, and the outcome is recorded
// after it, even if the caller has gone.
func (s *Service) test(ctx context.Context, start StartTest, send func(context.Context) (string, error)) (TestRecord, error) {
	started, err := s.useCases().startTest.Handle(ctx, start)
	if err != nil || started.Duplicate {
		return started.Test, err
	}
	// Whoever asked may leave; the provider and the record are not left
	// half done.
	ctx = context.WithoutCancel(ctx)
	sending, cancel := context.WithTimeout(ctx, testTimeout)
	defer cancel()
	t, reason := started.Test, ""
	t.ProviderID, err = send(sending)
	t.State = TestSent
	if err != nil {
		t.State, t.Error, reason = TestFailed, plain(err.Error()), testReason(err)
		if public, ok := errs.Public.Outer(err); ok {
			t.Error = public
		}
		if unanswered(err) {
			t.State = TestPending
		}
	}
	if _, err := s.useCases().finishTest.Handle(ctx, FinishTest{Start: start, Test: t, Reason: reason}); err != nil {
		s.logger().ErrorContext(ctx, "outcome of a test not recorded", slog.String("app", start.App), slog.String("action", start.Action), slog.Any("error", err))
		return t, err
	}
	return t, nil
}

// plain returns text without what PostgreSQL and JSON cannot take.
func plain(text string) string {
	return strings.ToValidUTF8(strings.ReplaceAll(text, "\x00", ""), "\uFFFD")
}

// unanswered reports whether err leaves open if the provider took the message:
// the connection to it was cut or timed out, once there was one. Sending again
// could then send twice.
func unanswered(err error) bool {
	for _, known := range []error{notifications.ErrRefused, notifications.ErrNotSent, notifications.ErrUnanswered} {
		if errors.Is(err, known) {
			return false
		}
	}
	if op, ok := errors.AsType[*net.OpError](err); ok && op.Op == "dial" {
		return false
	}
	if timeout, ok := errors.AsType[net.Error](err); ok && timeout.Timeout() {
		return true
	}
	for _, cut := range []error{io.EOF, io.ErrUnexpectedEOF, net.ErrClosed, syscall.ECONNRESET, syscall.EPIPE} {
		if errors.Is(err, cut) {
			return true
		}
	}
	return false
}

// testReason is the reason of a delivery that failed with err.
func testReason(err error) string {
	switch {
	case errors.Is(err, notify.ErrRateLimited):
		return notify.ReasonRateLimited
	case errors.Is(err, notifications.ErrRefused), errors.Is(err, templates.ErrNoText), errors.Is(err, templates.ErrTooLarge):
		return notify.ReasonRefused
	}
	return notify.ReasonError
}
