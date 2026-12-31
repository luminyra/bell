// Package console is the use cases of bell's web console that the other
// packages do not have: counting and searching deliveries across apps, how
// each channel is set up, sending a template as a test, and reading the
// audit log. Who may call them is the API's business.
package console

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/luminyra/bell/internal/application/audit"
	"github.com/luminyra/bell/internal/application/catalog"
	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/application/settings"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/wake"
	"github.com/luminyra/writ"
)

const (
	// DefaultPageSize and MaxPageSize are the sizes of pages.
	DefaultPageSize = 20
	MaxPageSize     = 100
	// MaxHours is how far back an overview goes.
	MaxHours = 720
	// Recent is how far back the status of a channel counts.
	Recent = 7 * 24 * time.Hour
	// failures bounds those of an overview.
	failures = 10
)

// Setup is whether an app can send on a channel.
type Setup int

// The setups.
const (
	Absent Setup = iota
	Disabled
	On
)

// ChannelStatus is how a channel is set up, without a secret, and how it did
// in the last Recent.
type ChannelStatus struct {
	Channel notify.Channel
	Setup   Setup
	// Version is the live one, and UpdateTime when the channel was changed.
	Version    int
	UpdateTime time.Time
	settings.Summary
	Limits []settings.Limit
	Stats
	// Problem is why the live version is not in use, and InUse the version in
	// its place, 0 for none.
	Problem string
	InUse   int
}

// Stats are the deliveries of a channel. Sent includes those known to be
// delivered.
type Stats struct {
	Sent, Failed, Pending, NotSent int64
	LastSent, LastFailed           time.Time
	// LastFailure is why the last failed one did.
	LastFailure string
	// LastError is what the provider said to it, and LastAddress whom it was
	// for.
	LastError, LastAddress string
}

// Overview is the deliveries of a while.
type Overview struct {
	Since    time.Time
	Channels map[notify.Channel]Stats
	Failures []Failure
	// Accepted notifications wait to be planned; Unplanned could not be.
	Accepted, Unplanned int64
}

// Failure is how many deliveries failed for a reason.
type Failure struct {
	App     string
	Channel notify.Channel
	Reason  string
	Count   int64
}

// Search selects notifications. Empty fields do not filter.
type Search struct {
	App string
	// Recipient is a whole user ID or address.
	Recipient string
	Template  string
	State     notify.State
	// Channel and DeliveryState are those of one delivery.
	Channel       notify.Channel
	DeliveryState notify.DeliveryState
	Since, Until  time.Time
	// Before, when not zero, is the last notification of the page before.
	Before notifications.Cursor
	Limit  int
}

// Page is a page of notifications. Next is the Before of the next page,
// zero on the last.
type Page struct {
	Notifications []notify.Notification
	Next          notifications.Cursor
}

// TestState is how a test ended.
type TestState string

// The states of a test. One stays pending when its process stopped before
// it could record the outcome, or when the provider did not answer and may
// have sent it; its Error then says how the call ended.
const (
	TestPending TestState = "pending"
	TestSent    TestState = "sent"
	TestFailed  TestState = "failed"
)

// TestRecord is a test that was asked for.
type TestRecord struct {
	App        string
	RequestID  string
	Digest     string
	State      TestState
	Error      string
	ProviderID string
	CreateTime time.Time
}

// Store reads notifications across apps and keeps tests.
type Store interface {
	Tx(ctx context.Context, fn func(ctx context.Context) error) error
	// Search lists notifications with their deliveries, the newest first.
	Search(ctx context.Context, q Search) ([]notify.Notification, error)
	// Stats counts the deliveries created since since by channel, of app
	// unless it is empty.
	Stats(ctx context.Context, app string, since time.Time) (map[notify.Channel]Stats, error)
	// Failures counts what failed since since, the most frequent first.
	Failures(ctx context.Context, app string, since time.Time, limit int) ([]Failure, error)
	// Unplanned counts the notifications created since since that wait to be
	// planned, and those whose planning failed.
	Unplanned(ctx context.Context, app string, since time.Time) (accepted, failed int64, err error)
	// ClaimTest stores a new test, or returns the earlier one of its app and
	// request ID with true.
	ClaimTest(ctx context.Context, t TestRecord) (TestRecord, bool, error)
	// FinishTest records the outcome of a test.
	FinishTest(ctx context.Context, t TestRecord) error
}

// Auditor records and reads audit events; *wake.Recorder is one.
type Auditor interface {
	audit.Recorder
	Query(ctx context.Context, q wake.Query) (wake.Page, error)
}

// Live knows which settings are in use, as *live.Settings does.
type Live interface {
	// Problem says why the live version of a channel is not in use, nil when
	// it is, and which one is in its place, 0 for none.
	Problem(app string, c notify.Channel) (inUse int, err error)
	// InUse returns an app with the settings that are in use, also while the
	// stored ones cannot be read; false when there are none.
	InUse(app string) (settings.App, bool)
}

// Trials open a channel to send one message through it.
type Trials interface {
	// Trial returns senders that have the version v of a channel and no other,
	// and what notifications.App says of it. A webhook is posted at once.
	Trial(v settings.Version) (notifications.Senders, notifications.App, error)
}

// Service is the use cases.
type Service struct {
	Store Store
	// Settings are the apps and their channels, and Live says which of the
	// settings are in use.
	Settings      *settings.Service
	Live          Live
	Trials        Trials
	Catalog       *catalog.Service
	Notifications *notifications.Service
	Audit         Auditor
	// Layers are the outermost layers of every use case, and Commit runs
	// each command in a transaction. Nil runs it in one of the Store.
	Layers []writ.Layer
	Commit writ.Layer
	// Now is the clock. Nil means time.Now.
	Now    func() time.Time
	Logger *slog.Logger

	once sync.Once
	uc   useCases
}

type useCases struct {
	startTest  writ.Command[StartTest, Started]
	finishTest writ.Command[FinishTest, struct{}]

	overview writ.Query[GetOverview, Overview]
	channels writ.Query[ListChannels, []ChannelStatus]
	search   writ.Query[Search, Page]
	events   writ.Query[wake.Query, wake.Page]
}

func (s *Service) useCases() *useCases {
	s.once.Do(func() {
		commit := s.Commit
		if commit == nil {
			commit = writ.Transaction(s.Store)
		}
		writes := append(slices.Clone(s.Layers), writ.Validate(), commit)
		reads := append(slices.Clone(s.Layers), writ.Validate())
		s.uc = useCases{
			startTest:  writ.NewCommand("console.StartTest", startTest{s}, writes...),
			finishTest: writ.NewCommand("console.FinishTest", finishTest{s}, writes...),

			overview: writ.NewQuery("console.Overview", writ.Func[GetOverview, Overview](s.overview), reads...),
			channels: writ.NewQuery("console.Channels", writ.Func[ListChannels, []ChannelStatus](s.channels), reads...),
			search:   writ.NewQuery("console.Search", writ.Func[Search, Page](s.search), reads...),
			events:   writ.NewQuery("console.AuditEvents", writ.Func[wake.Query, wake.Page](s.Audit.Query), slices.Clone(s.Layers)...),
		}
	})
	return &s.uc
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Service) logger() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}
	return slog.Default()
}

// serves returns notify.ErrUnknownApp unless app is one of bell's.
func (s *Service) serves(ctx context.Context, app string) error {
	_, err := s.Settings.App(ctx, app)
	return err
}
