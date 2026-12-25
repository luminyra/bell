package coffer_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/bell/internal/port/coffer"
	"github.com/luminyra/coffer/event"
	"github.com/luminyra/resil"
)

// bell records what it is asked, and fails to send to the users of fails.
type bell struct {
	sent   []notifications.Draft
	closed []string
	fails  map[string]error
	// admins, known and err answer for ward.
	admins []string
	known  bool
	err    error
}

func (b *bell) Send(_ context.Context, _ string, d notifications.Draft) (notify.Notification, bool, error) {
	b.sent = append(b.sent, d)
	return notify.Notification{}, false, b.fails[d.Recipient.UserID]
}

func (b *bell) CloseThread(_ context.Context, c notifications.CloseThread) error {
	b.closed = append(b.closed, c.Thread.Key+" "+c.Thread.Time.Format("15:04:05.000000")+" "+c.Words(c.Outcome))
	return b.fails["close"]
}

func (b *bell) CredentialAdmins(context.Context, string, string) ([]string, bool, error) {
	return b.admins, b.known, b.err
}

func (b *bell) told() string {
	var out []string
	for _, d := range b.sent {
		out = append(out, d.Recipient.UserID+" "+d.Template)
	}
	return strings.Join(out, ", ")
}

var at = time.Date(2026, 5, 1, 8, 0, 0, 0, time.UTC)

func handle(t *testing.T, b *bell, typ event.Type, change func(*event.ApprovalData)) error {
	t.Helper()
	d := event.ApprovalData{
		AppID: "shop", UserID: "machine_1", OwnerID: "owner", OrganizationID: "org", InvocationID: "inv", Action: "x.y", Effect: event.Read,
		CredentialID: "cred", CredentialName: "Key", GrantorID: "grantor", RequestTime: at, ExpireTime: at.Add(time.Hour), URL: "https://c.example/inv",
	}
	if change != nil {
		change(&d)
	}
	body, err := json.Marshal(event.Message[event.ApprovalData]{Type: typ, Timestamp: at, Data: d})
	if err != nil {
		t.Fatal(err)
	}
	n := &coffer.Notices{Service: b, Approvers: b, Serves: func(app string) bool { return app == "shop" }, Now: func() time.Time { return at }, Logger: slog.New(slog.DiscardHandler)}
	return n.Handlers().Handle(t.Context(), "evt", body)
}

// While ward does not answer, a request comes again without end, but for its
// own.
func TestWardDoesNotAnswer(t *testing.T) {
	b := &bell{err: notifications.ErrUnanswered}
	if err := handle(t, b, event.ApprovalRequested, nil); !errors.Is(err, resil.ErrRejected) || !errors.Is(err, notifications.ErrUnanswered) {
		t.Errorf("counted: %v", err)
	}
	if err := handle(t, b, event.ApprovalRequested, func(d *event.ApprovalData) { d.ExpireTime = at }); err != nil || len(b.sent) != 0 {
		t.Errorf("expired: %v, told %s", err, b.told())
	}
}

func TestWhoIsTold(t *testing.T) {
	requested, down := templates.CofferRequested.Name, errors.New("down")
	for name, c := range map[string]struct {
		bell   bell
		typ    event.Type
		change func(*event.ApprovalData)
		want   string
		closed string
		err    error
	}{
		"managers":           {bell: bell{admins: []string{"a", "b"}, known: true}, typ: event.ApprovalRequested, want: "a " + requested + ", b " + requested, closed: "coffer:inv 07:59:59.999999 coffer.todo.superseded"},
		"no managers":        {bell: bell{known: true}, typ: event.ApprovalRequested, closed: "coffer:inv 07:59:59.999999 coffer.todo.superseded"},
		"ward not asked":     {typ: event.ApprovalRequested, want: "grantor " + requested, closed: "coffer:inv 07:59:59.999999 coffer.todo.superseded"},
		"ward down":          {bell: bell{err: down}, typ: event.ApprovalRequested, err: down, closed: "coffer:inv 07:59:59.999999 coffer.todo.superseded"},
		"personal":           {bell: bell{admins: []string{"a"}}, typ: event.ApprovalRequested, change: func(d *event.ApprovalData) { d.OrganizationID = "" }, want: "grantor " + requested, closed: "coffer:inv 07:59:59.999999 coffer.todo.superseded"},
		"nobody":             {typ: event.ApprovalRequested, change: func(d *event.ApprovalData) { d.GrantorID = "" }, closed: "coffer:inv 07:59:59.999999 coffer.todo.superseded"},
		"expired on the way": {typ: event.ApprovalRequested, change: func(d *event.ApprovalData) { d.ExpireTime = at }, closed: "coffer:inv 07:59:59.999999 coffer.todo.superseded"},
		"one deleted": {bell: bell{admins: []string{"a", "b"}, known: true, fails: map[string]error{"a": notify.ErrUserDeleted}}, typ: event.ApprovalRequested,
			want: "a " + requested + ", b " + requested, closed: "coffer:inv 07:59:59.999999 coffer.todo.superseded"},
		"closed before":  {bell: bell{fails: map[string]error{"grantor": notify.ErrThreadClosed}}, typ: event.ApprovalRequested, want: "grantor " + requested, closed: "coffer:inv 07:59:59.999999 coffer.todo.superseded"},
		"not wordable":   {bell: bell{fails: map[string]error{"owner": notify.Invalid("x", "x")}}, typ: event.ApprovalDenied, want: "owner coffer.approval.denied", closed: "coffer:inv 08:00:00.000000 coffer.todo.denied"},
		"database down":  {bell: bell{fails: map[string]error{"owner": down}}, typ: event.ApprovalDenied, want: "owner coffer.approval.denied", closed: "coffer:inv 08:00:00.000000 coffer.todo.denied", err: down},
		"closing fails":  {bell: bell{fails: map[string]error{"close": down}}, typ: event.ApprovalDenied, closed: "coffer:inv 08:00:00.000000 coffer.todo.denied", err: down},
		"approved":       {typ: event.ApprovalApproved, change: func(d *event.ApprovalData) { d.DeciderID = "a" }, want: "owner coffer.approval.approved", closed: "coffer:inv 08:00:00.000000 coffer.todo.approved"},
		"by the owner":   {typ: event.ApprovalApproved, change: func(d *event.ApprovalData) { d.DeciderID = "owner" }, closed: "coffer:inv 08:00:00.000000 coffer.todo.approved"},
		"an account":     {typ: event.ApprovalDenied, change: func(d *event.ApprovalData) { d.UserID, d.OwnerID = "agent", "" }, want: "agent coffer.approval.denied", closed: "coffer:inv 08:00:00.000000 coffer.todo.denied"},
		"nobody's agent": {typ: event.ApprovalDenied, change: func(d *event.ApprovalData) { d.OwnerID = "" }, closed: "coffer:inv 08:00:00.000000 coffer.todo.denied"},
		"undecided":      {typ: event.ApprovalExpired, want: "owner coffer.approval.expired", closed: "coffer:inv 08:00:00.000000 coffer.todo.expired"},
		"unused":         {typ: event.ApprovalExpired, change: func(d *event.ApprovalData) { d.DeciderID = "owner" }, want: "owner coffer.approval.unused", closed: "coffer:inv 08:00:00.000000 coffer.todo.approved"},
		"canceled":       {typ: event.ApprovalCanceled, closed: "coffer:inv 08:00:00.000000 coffer.todo.canceled"},
		"canceled later": {typ: event.ApprovalCanceled, change: func(d *event.ApprovalData) { d.DeciderID = "a" }, closed: "coffer:inv 08:00:00.000000 coffer.todo.approved"},
		"another app":    {typ: event.ApprovalRequested, change: func(d *event.ApprovalData) { d.AppID = "games" }},
		"no invocation":  {typ: event.ApprovalRequested, change: func(d *event.ApprovalData) { d.InvocationID = "" }},
	} {
		b := c.bell
		if err := handle(t, &b, c.typ, c.change); !errors.Is(err, c.err) {
			t.Errorf("%s: %v", name, err)
		}
		if got, closed := b.told(), strings.Join(b.closed, ", "); got != c.want || closed != c.closed {
			t.Errorf("%s: told %q, want %q; closed %q, want %q", name, got, c.want, closed, c.closed)
		}
	}
}

// A notice says what is asked for and until when, and names nobody else.
func TestWhatIsTold(t *testing.T) {
	set, err := templates.Load(templates.Options{})
	if err != nil {
		t.Fatal(err)
	}
	b := &bell{admins: []string{"a"}, known: true}
	for _, typ := range event.Types {
		if err := handle(t, b, typ, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := handle(t, b, event.ApprovalExpired, func(d *event.ApprovalData) { d.DeciderID = "a" }); err != nil {
		t.Fatal(err)
	}
	if len(b.sent) != 5 {
		t.Fatalf("told: %s", b.told())
	}
	keys := map[string]bool{}
	names := []string{"coffer.todo.approved", "coffer.todo.denied", "coffer.todo.expired", "coffer.todo.superseded", "coffer.todo.canceled", "coffer.todo.withdrawn"}
	for i, d := range b.sent {
		if asks := i == 0; asks != (d.Thread.Key == "coffer:inv") || !d.ExpireTime.Equal(at.Add(map[bool]time.Duration{true: time.Hour, false: 24 * time.Hour}[asks])) || asks != (d.Organization == "org") {
			t.Errorf("%s: thread %+v, expires %v, for %q", d.Template, d.Thread, d.ExpireTime, d.Organization)
		}
		if d.IdempotencyKey != "coffer:evt:"+d.Recipient.UserID {
			t.Errorf("key: %s", d.IdempotencyKey)
		}
		keys[d.IdempotencyKey] = true
		names = append(names, d.Template)
		for k, v := range d.Data {
			if slices.ContainsFunc([]string{"machine_1", "owner", "grantor", "cred", "org"}, func(id string) bool { return v == id }) {
				t.Errorf("%s: data %s names %s", d.Template, k, v)
			}
		}
	}
	for _, name := range names {
		tmpl, ok := set.Template(name)
		if !ok {
			t.Fatalf("no template %s", name)
		}
		for _, c := range tmpl.Channels {
			en, err1 := set.Render("en", tmpl, c, b.sent[0].Data)
			zh, err2 := set.Render("zh-CN", tmpl, c, b.sent[0].Data)
			if err := errors.Join(err1, err2); err != nil {
				t.Errorf("%s by %s: %v", name, c, err)
			}
			if en.Title+en.Subject == zh.Title+zh.Subject || en.Body+en.Text == zh.Body+zh.Text {
				t.Errorf("%s by %s has no Chinese: %+v", name, c, zh)
			}
			for _, x := range []templates.Content{en, zh} {
				if all := x.Subject + x.Text + x.Title + x.Body; !strings.Contains(all, "x.y") || strings.Contains(all, "{") {
					t.Errorf("%s by %s: %+v", name, c, x)
				}
			}
		}
	}
	if coffer.Time(time.Time{}) != "" || coffer.Time(at) != "2026-05-01 08:00 UTC" {
		t.Error(coffer.Time(at))
	}
}
