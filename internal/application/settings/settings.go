// Package settings is the use cases of what operators set up in bell's web
// console: which apps of ward bell serves, with their default language,
// categories and rate limits, the keys of their backends, and their channels.
// All of it is in the database, and a change holds for every replica within
// about a second; package live keeps what the sending path reads.
//
// The settings of a channel are names and values, such as addr or
// aliyun.sign_name, whose meaning belongs to the [Providers]. Those that are
// secret are sealed before they are stored and can be used and replaced, but
// not read back: what is shown of one is its hint. Every save is a version
// that can be made live again.
package settings

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/luminyra/bell/internal/application/audit"
	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/conf/stored"
	"github.com/luminyra/writ"
)

const (
	// KeepVersions is how many versions of a channel are kept.
	KeepVersions = 10
	// MaxKeys bounds the keys of an app, and MaxList its categories and its
	// limits.
	MaxKeys = 20
	MaxList = 50
	// maxValues bounds the settings of a channel, in bytes.
	maxValues = 64 << 10
)

// App is an app of ward that bell serves.
type App struct {
	// ID is the app's ID at ward, the aud of its access tokens.
	ID string
	// Enabled says that bell takes notifications of the app and sends them.
	Enabled bool
	// DefaultLocale words notifications for users who chose no language, and
	// is the one that the app's templates must be complete in.
	DefaultLocale string
	// Categories group the app's templates, besides the built-in ones.
	Categories []templates.Category
	Limits     []Limit
	// WardKey is one of the app's secret keys at ward, sealed, with which bell
	// reads users' verified addresses and push tokens, and WardKeyHint its
	// end. Without it, users get no mail, texts or push notifications unless
	// Send names an address.
	WardKey, WardKeyHint string
	// Revision is that of all settings when the app was changed last.
	Revision               int64
	CreateTime, UpdateTime time.Time
	// Problem, when not nil, is why DefaultLocale, Categories and Limits
	// cannot be used as they are stored. The rest of the app is as it says.
	Problem error
}

// Limit is how many notifications one channel of an app sends per window, to
// one recipient or in all.
type Limit struct {
	Channel notify.Channel
	// Per is recipient or app.
	Per    string
	Limit  int
	Window time.Duration
}

// Key is a bk_ key of an app's backends.
type Key struct {
	ID   string
	App  string
	Name string
	// Digest is the SHA-256 of the key, in hex, and Hint its end.
	Digest, Hint string
	// Admin says that the key may also edit the app's templates.
	Admin      bool
	CreateTime time.Time
	CreatedBy  string
}

// Channel is a channel that an app has set up.
type Channel struct {
	App     string
	Channel notify.Channel
	Enabled bool
	// Live is the version in use, and Latest the last one saved.
	Live, Latest int
	// Revision is that of all settings when the channel was changed last.
	Revision               int64
	CreateTime, UpdateTime time.Time
}

// Version is the settings of a channel as they were saved once.
type Version struct {
	App     string
	Channel notify.Channel
	Number  int
	// Revision is that of all settings when the version was saved. No two
	// versions of a channel have the same, not even when the channel was
	// deleted and set up again meanwhile.
	Revision int64
	stored.Values
	// Problem, when not nil, is why the version cannot be read.
	Problem    error
	CreateTime time.Time
	CreatedBy  string
}

// Configured is a channel with its live version.
type Configured struct {
	Channel
	Version Version
}

// Everything is all that the sending path needs. An app or a version that
// cannot be used is there, with its Problem.
type Everything struct {
	Apps     []App
	Keys     []Key
	Channels []Configured
}

// Summary says how a channel is set up, without a secret.
type Summary struct {
	// Providers are whom it sends through, such as aliyun, or apns and fcm.
	Providers []string
	// Sender is whom it sends as: a From address, a signature, a number, or
	// the ID of a company's app; for a webhook, the endpoint's host.
	Sender string
	// People says that a chat channel reaches people, and Groups are the
	// names of its groups.
	People bool
	Groups []string
	// Countries are the calling codes that texts may go to. Empty is all.
	Countries []string
}

// Store keeps the settings. All of its writes happen in a transaction that
// called Touch first.
type Store interface {
	Tx(ctx context.Context, fn func(ctx context.Context) error) error
	// Touch counts up the revision of all settings, and keeps others from
	// changing any until the transaction of ctx ends.
	Touch(ctx context.Context) error
	// SettingsRevision returns the revision of all settings.
	SettingsRevision(ctx context.Context) (int64, error)
	Everything(ctx context.Context) (Everything, error)

	// Apps lists the apps by ID.
	Apps(ctx context.Context) ([]App, error)
	// App returns an app, or notify.ErrUnknownApp.
	App(ctx context.Context, id string) (App, error)
	AddApp(ctx context.Context, a App) error
	SaveApp(ctx context.Context, a App) error
	// DeleteApp deletes an app with its keys, channels and templates.
	DeleteApp(ctx context.Context, id string) error
	// AppUsed reports whether notifications, inbox items or preferences of
	// the app are kept.
	AppUsed(ctx context.Context, id string) (bool, error)
	// EmptyApp deletes up to limit rows of what is kept of an app that
	// DeleteApp deleted, and returns how many it did.
	EmptyApp(ctx context.Context, id string, limit int) (int, error)
	// CategoriesInUse returns the categories of the app's live templates.
	CategoriesInUse(ctx context.Context, id string) ([]string, error)

	// Keys lists the keys of an app, the oldest first.
	Keys(ctx context.Context, app string) ([]Key, error)
	AddKey(ctx context.Context, k Key) error
	// DeleteKey deletes a key and returns it, or notify.ErrUnknownKey.
	DeleteKey(ctx context.Context, app, id string) (Key, error)

	// Channels lists the channels that an app has set up.
	Channels(ctx context.Context, app string) ([]Configured, error)
	// Channel returns one, or notify.ErrUnknownChannel.
	Channel(ctx context.Context, app string, c notify.Channel) (Configured, error)
	AddChannel(ctx context.Context, c Channel) error
	SaveChannel(ctx context.Context, c Channel) error
	DeleteChannel(ctx context.Context, app string, c notify.Channel) error
	AddChannelVersion(ctx context.Context, v Version) error
	// ChannelVersion returns a version, or notify.ErrUnknownChannelVersion.
	ChannelVersion(ctx context.Context, app string, c notify.Channel, number int) (Version, error)
	// ChannelVersions lists the versions, the newest first.
	ChannelVersions(ctx context.Context, app string, c notify.Channel) ([]Version, error)
	// PruneChannelVersions deletes all but the newest versions and the live
	// one.
	PruneChannelVersions(ctx context.Context, app string, c notify.Channel, keep int) error
}

// Providers know what the settings of each channel mean.
type Providers interface {
	// Check reports what is wrong with the settings of a channel, secrets
	// among them, as an error matching notify.ErrInvalid that shows no value.
	Check(c notify.Channel, values map[string]string) error
	// Shape says which settings a channel has, and which are secrets.
	Shape(c notify.Channel) stored.Shape
	// SentTo returns the settings that say to which server a secret is sent.
	SentTo(c notify.Channel, secret string) []string
	// Describe says how a version is set up.
	Describe(v Version) Summary
}

// Ward is what the use cases ask of ward.
type Ward interface {
	// Names returns what ward calls the apps, by ID: their ID for those that it
	// has no name of, also when ward does not answer.
	Names(ctx context.Context, apps ...string) map[string]string
	// Has reports whether ward has an app.
	Has(ctx context.Context, app string) (bool, error)
	// CheckKey reports whether key is one of app's secret keys, and whether
	// ward says that it only reads.
	CheckKey(ctx context.Context, app, key string) (ok, readOnly bool, err error)
	// Refuses reports whether ward takes key no longer for one of app's, as of
	// about a minute ago. It is false when ward does not say.
	Refuses(ctx context.Context, app, key string) bool
}

// Service is the use cases.
type Service struct {
	Store     Store
	Secrets   stored.Sealer
	Providers Providers
	// Ward, when nil, is not asked: apps are called by their IDs, and neither
	// they nor their ward keys are checked.
	Ward Ward
	// NoWardKeys says that bell has no address of ward to use such a key with.
	NoWardKeys bool
	// ConsoleApp is the app that operators sign in to. bell tells its users of
	// what waits for them in the platform's services, and serves it in no other
	// way (see package operators), since whoever is its backend can make its users operators: it has no
	// keys of bell's, so that no backend sends for it, and its key at ward only
	// reads, so that whoever gets into bell makes nobody an operator.
	ConsoleApp string
	// Changed, when set, is called after each committed change.
	Changed func(ctx context.Context)
	// Layers are the outermost layers of every use case, and Commit runs each
	// command in a transaction. Nil runs it in one of the Store.
	Layers []writ.Layer
	Commit writ.Layer
	// Now is the clock. Nil means time.Now.
	Now    func() time.Time
	Audit  audit.Recorder
	Logger *slog.Logger

	once sync.Once
	uc   useCases
}

type useCases struct {
	createApp  writ.Command[CreateApp, App]
	updateApp  writ.Command[UpdateApp, App]
	setWardKey writ.Command[SetWardKey, App]
	deleteApp  writ.Command[DeleteApp, struct{}]
	appGone    writ.Command[appGone, struct{}]
	createKey  writ.Command[CreateKey, NewKey]
	revokeKey  writ.Command[RevokeKey, struct{}]

	saveChannel     writ.Command[SaveChannel, Configured]
	switchChannel   writ.Command[SwitchChannel, Configured]
	rollbackChannel writ.Command[RollbackChannel, Configured]
	deleteChannel   writ.Command[DeleteChannel, struct{}]
}

func (s *Service) useCases() *useCases {
	s.once.Do(func() {
		commit := s.Commit
		if commit == nil {
			commit = writ.Transaction(s.Store)
		}
		layers := append(slices.Clone(s.Layers), writ.Validate(), commit)
		s.uc = useCases{
			createApp:  writ.NewCommand("settings.CreateApp", createApp{s}, layers...),
			updateApp:  writ.NewCommand("settings.UpdateApp", updateApp{s}, layers...),
			setWardKey: writ.NewCommand("settings.SetWardKey", setWardKey{s}, layers...),
			deleteApp:  writ.NewCommand("settings.DeleteApp", deleteApp{s}, layers...),
			appGone:    writ.NewCommand("settings.AppGone", appGoneHandler{s}, layers...),
			createKey:  writ.NewCommand("settings.CreateKey", createKey{s}, layers...),
			revokeKey:  writ.NewCommand("settings.RevokeKey", revokeKey{s}, layers...),

			saveChannel:     writ.NewCommand("settings.SaveChannel", saveChannel{s}, layers...),
			switchChannel:   writ.NewCommand("settings.SwitchChannel", switchChannel{s}, layers...),
			rollbackChannel: writ.NewCommand("settings.RollbackChannel", rollbackChannel{s}, layers...),
			deleteChannel:   writ.NewCommand("settings.DeleteChannel", deleteChannel{s}, layers...),
		}
	})
	return &s.uc
}

// changed runs a command and, once it has committed, says so.
func changed[C, R any](ctx context.Context, s *Service, command writ.Command[C, R], c C) (R, error) {
	r, err := command.Handle(ctx, c)
	if err == nil && s.Changed != nil {
		s.Changed(ctx)
	}
	return r, err
}

func (s *Service) now() time.Time {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	return now().UTC().Truncate(time.Microsecond)
}
