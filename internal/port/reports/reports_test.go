package reports_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/bell/internal/port/reports"
	larkevent "github.com/luminyra/lark/event"
	murmurevent "github.com/luminyra/murmur/event"
	"github.com/luminyra/resil"
)

// bell records what it is asked, and answers for ward.
type bell struct {
	sent   []notifications.Draft
	closed []string
	users  []string
	known  bool
	err    error
	fails  error
	off    bool
}

func (b *bell) Send(_ context.Context, app string, d notifications.Draft) (notify.Notification, bool, error) {
	if app != "console" {
		return notify.Notification{}, false, errors.New("another app")
	}
	b.sent = append(b.sent, d)
	return notify.Notification{}, false, b.fails
}

func (b *bell) CloseThread(_ context.Context, c notifications.CloseThread) error {
	b.closed = append(b.closed, c.App+" "+c.Thread.Key+" "+string(c.Outcome)+" "+c.Words(c.Outcome))
	return b.fails
}

func (b *bell) RoleHolders(_ context.Context, app string, roles []string) ([]string, bool, error) {
	if app != "console" || len(roles) != 1 || !strings.HasSuffix(roles[0], ".admin") {
		return nil, true, errors.New("asked for something else")
	}
	return b.users, b.known, b.err
}

func (b *bell) notices(source string) *reports.Notices {
	return &reports.Notices{
		Source: source, Service: b, Reviewers: b, App: "console", Roles: []string{source + ".admin"}, URL: "https://c.example/{app}/{report}",
		Names:  func(context.Context, ...string) map[string]string { return map[string]string{"shop": "Shop"} },
		Serves: func(app string) bool { return app == "console" && !b.off }, Logger: slog.New(slog.DiscardHandler),
	}
}

func body[D any](t *testing.T, typ string, d D) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]any{"type": typ, "timestamp": time.Now(), "data": d})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func lark(app string, id int64, outcome larkevent.Outcome) larkevent.ReportData {
	return larkevent.ReportData{AppID: app, ReportID: id, Kind: "spam", MessageCount: 2, Outcome: outcome, ReporterID: "r", UserIDs: []string{"s"}}
}

func TestOpened(t *testing.T) {
	created := body(t, "report.created", lark("shop", 7, ""))
	down := errors.New("down")
	for name, c := range map[string]struct {
		bell  bell
		body  []byte
		sent  int
		waits bool
		err   error
	}{
		"two":             {bell: bell{users: []string{"a", "b"}, known: true}, body: created, sent: 2},
		"nobody":          {bell: bell{known: true}, body: created, waits: true},
		"no key":          {body: created, waits: true},
		"not served":      {bell: bell{off: true, users: []string{"a"}, known: true}, body: created, waits: true},
		"no answer":       {bell: bell{known: true, err: notifications.ErrUnanswered}, body: created, waits: true, err: notifications.ErrUnanswered},
		"key refused":     {bell: bell{known: true, err: notifications.ErrWardKey}, body: created, waits: true, err: notifications.ErrWardKey},
		"ward refuses":    {bell: bell{known: true, err: down}, body: created, waits: true, err: down},
		"settled already": {bell: bell{users: []string{"a", "b"}, known: true, fails: notify.ErrThreadClosed}, body: created, sent: 2},
		"not wordable":    {bell: bell{users: []string{"a"}, known: true, fails: notify.Invalid("x", "x")}, body: created, sent: 1},
		"database down":   {bell: bell{users: []string{"a", "b"}, known: true, fails: down}, body: created, sent: 1, err: down},
		"no report":       {bell: bell{users: []string{"a"}, known: true}, body: body(t, "report.created", lark("shop", 0, ""))},
		"a message":       {bell: bell{users: []string{"a"}, known: true}, body: body(t, "message.created", map[string]string{"appId": "shop"})},
		"no event":        {body: []byte("x"), err: larkevent.ErrMalformed},
	} {
		b := c.bell
		err := b.notices(reports.Lark).Handle(t.Context(), "e", c.body)
		if errors.Is(err, resil.ErrRejected) != c.waits || c.err != nil && !errors.Is(err, c.err) || !c.waits && c.err == nil && err != nil || len(b.sent) != c.sent {
			t.Errorf("%s: sent %d, %v", name, len(b.sent), err)
		}
	}
}

func TestWhatIsTold(t *testing.T) {
	b := &bell{users: []string{"a"}, known: true}
	if err := b.notices(reports.Lark).Handle(t.Context(), "e", body(t, "report.created", lark("shop", 7, ""))); err != nil {
		t.Fatal(err)
	}
	for i, d := range []murmurevent.ReportData{{AppID: "sh/op", CaseID: "c", ReportID: "1", PostID: "p", Kind: "x"}, {AppID: "sh/op", CaseID: "c", ReportID: "2", PostID: "p", CommentID: "k"}} {
		if err := b.notices(reports.Murmur).Handle(t.Context(), string(rune('a'+i)), body(t, "report.created", d)); err != nil {
			t.Fatal(err)
		}
	}
	d := b.sent[0]
	if d.Template != "lark.report.created" || d.Thread.Key != "lark:7" || !d.ExpireTime.IsZero() || d.IdempotencyKey != "lark:7:a" ||
		d.Data["app"] != "Shop" || d.Data["url"] != "https://c.example/shop/7" || d.Data["kind"] != "spam" || len(d.Data) != 4 {
		t.Errorf("%+v", d)
	}
	post, comment := b.sent[1], b.sent[2]
	if post.Template != "murmur.report.post" || comment.Template != "murmur.report.comment" || post.IdempotencyKey != comment.IdempotencyKey ||
		post.Data["app"] != "sh/op" || post.Data["url"] != "https://c.example/sh%2Fop/c" {
		t.Errorf("%+v\n%+v", post, comment)
	}
}

func TestSettled(t *testing.T) {
	b := &bell{off: true}
	for _, o := range []larkevent.Outcome{larkevent.Dismissed, larkevent.Upheld} {
		if err := b.notices(reports.Lark).Handle(t.Context(), "e", body(t, "report.settled", lark("shop", 7, o))); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range []murmurevent.Resolution{murmurevent.Dismissed, murmurevent.TakenDown, murmurevent.UserDeleted, "new"} {
		if err := b.notices(reports.Murmur).Handle(t.Context(), "e", body(t, "report.settled", murmurevent.SettledData{AppID: "shop", CaseID: "c", Resolution: r})); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{
		"console lark:7 dismissed lark.todo.dismissed", "console lark:7 upheld lark.todo.upheld",
		"console murmur:c dismissed murmur.todo.dismissed", "console murmur:c upheld murmur.todo.upheld", "console murmur:c canceled murmur.todo.canceled",
		"console murmur:c upheld murmur.todo.upheld",
	}
	if strings.Join(b.closed, "\n") != strings.Join(want, "\n") {
		t.Errorf("%s", strings.Join(b.closed, "\n"))
	}
	b.fails = errors.New("down")
	if err := b.notices(reports.Lark).Handle(t.Context(), "e", body(t, "report.settled", lark("shop", 7, larkevent.Dismissed))); !errors.Is(err, b.fails) {
		t.Error(err)
	}
	if got := reports.Todo(reports.Lark, notify.Withdrawn) + reports.Todo(reports.Murmur, notify.Withdrawn); got != "lark.todo.withdrawnmurmur.todo.withdrawn" {
		t.Error(got)
	}
}
