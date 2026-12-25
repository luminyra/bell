package rpc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/errs"
	"github.com/luminyra/trans/rpc"
	"github.com/luminyra/trans/rpc/mw"
	"github.com/luminyra/writ"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// TestRefused has a use case fail in every way: what the caller got wrong is
// logged at info, and what failed in bell at error.
func TestRefused(t *testing.T) {
	refused := []error{
		notify.ErrNotFound, notify.ErrUnknownTemplate, notify.ErrUnknownVersion, notify.ErrUnknownApp, notify.ErrUnknownChannel, notify.ErrUnknownChannelVersion, notify.ErrUnknownKey,
		notify.ErrInvalid, notify.Invalid("name", "Give it a name."), notify.InternalAddress("addr"),
		notify.ErrTemplateExists, notify.ErrTemplateChanged, notify.ErrAppExists, notify.ErrAppInUse, notify.ErrSettingsChanged, notify.ErrNotResendable,
		notify.ErrRateLimited, notify.ErrUserDeleted, notify.ErrThreadClosed,
		fmt.Errorf("load: %w", notify.ErrNotFound), context.Canceled, writ.ErrForbidden,
	}
	failed := []error{
		errors.New("connection refused"), context.DeadlineExceeded,
		notify.ErrAppUnusable, notify.ErrWardUnavailable, fmt.Errorf("%w: %w", notify.ErrWardUnavailable, errors.New("down")),
		// ward's answer to bell is not bell's to its caller.
		fmt.Errorf("%w: %w", notifications.ErrWardKey, status.Error(codes.PermissionDenied, "revoked")), status.Error(codes.NotFound, "from ward"),
		errs.Sentinel("new", errs.Code.Attr("BELL_NEW")), // which nobody listed.
	}
	for level, list := range map[string][]error{"INFO": refused, "ERROR": failed} {
		for _, err := range list {
			var out bytes.Buffer
			q := writ.NewQuery("test.Get", writ.Func[string, string](func(context.Context, string) (string, error) { return "", err }),
				writ.Log(slog.New(slog.NewTextHandler(&out, nil)), writ.RefusedWhen(Refused)))
			if _, got := q.Handle(t.Context(), ""); !errors.Is(got, err) {
				t.Errorf("%v became %v", err, got)
			}
			if !strings.Contains(out.String(), "level="+level+" ") {
				t.Errorf("%v: %s, want %s", err, out.String(), level)
			}
		}
	}
	// The log of requests agrees about all that bell answers.
	for reason := range answers {
		err := errs.Sentinel(reason, errs.Code.Attr(reason))
		if fault := mw.CodeLevel(status.Code(rpc.Public(ToPublic(err)))) > slog.LevelInfo; fault == Refused(err) {
			t.Errorf("%s: a fault for the log of requests: %v", reason, fault)
		}
	}
}
