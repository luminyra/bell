package settings

import (
	"context"
	"errors"
	"maps"
	"strings"

	"github.com/luminyra/bell/internal/application/audit"
	"github.com/luminyra/bell/internal/application/operators"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/conf/stored"
)

// SaveChannel replaces the settings of a channel with a new version, which is
// live at once, or sets the channel up.
type SaveChannel struct {
	App     string
	Channel notify.Channel
	// Revision is that of the channel when it was read, 0 for one that is not
	// set up. When it has changed, it is notify.ErrSettingsChanged.
	Revision int64
	Enabled  bool
	// Settings are all that are no secret; an empty one is one not given.
	Settings map[string]string
	// Secrets are the secrets that are new, and Keep names those that stay as
	// they are in the live version. Any other is dropped.
	Secrets map[string]string
	Keep    []string
}

// Validate checks the channel and the size of the settings.
func (c SaveChannel) Validate() error {
	if !c.Channel.Valid() {
		return notify.Invalid("channel", "Name a channel.")
	}
	size := 0
	for name, value := range c.Settings {
		size += len(name) + len(value)
	}
	for name, value := range c.Secrets {
		size += len(name) + len(value)
	}
	if size > maxValues {
		return notify.Invalid("settings", "The settings are larger than 64 KiB.")
	}
	return nil
}

// admits refuses a channel that the app of the operators may not have, as an
// error matching notify.ErrInvalid: see package operators.
func (s *Service) admits(app string, c notify.Channel) error {
	if app != "" && app == s.ConsoleApp && !operators.Uses(c) {
		return notify.Invalid("channel", "Operators sign in to this app. bell tells them of what waits for them by the inbox, email and push alone.")
	}
	return nil
}

type saveChannel struct{ s *Service }

func (h saveChannel) Handle(ctx context.Context, c SaveChannel) (Configured, error) {
	s := h.s
	if err := s.admits(c.App, c.Channel); err != nil {
		return Configured{}, err
	}
	if _, err := s.change(ctx, c.App); err != nil {
		return Configured{}, err
	}
	now, err := s.Store.Channel(ctx, c.App, c.Channel)
	missing := errors.Is(err, notify.ErrUnknownChannel)
	if err != nil && !missing {
		return Configured{}, err
	}
	if now.Revision != c.Revision {
		return Configured{}, notify.ErrSettingsChanged
	}
	next, err := stored.Change{Plain: c.Settings, Secrets: c.Secrets, Keep: c.Keep}.Apply(now.Version.Values, s.Secrets, now.Version.Binding(),
		s.Providers.Shape(c.Channel), func(secret string) []string { return s.Providers.SentTo(c.Channel, secret) })
	if err != nil {
		return Configured{}, Refused(err)
	}
	values := maps.Clone(next.Plain)
	maps.Copy(values, next.Secrets)
	if err := s.Providers.Check(c.Channel, values); err != nil {
		return Configured{}, err
	}
	if missing {
		return s.AddChannel(ctx, c.App, c.Channel, next.Plain, next.Secrets, c.Enabled)
	}
	if len(next.Changed) == 0 && now.Version.Problem == nil {
		// Only the switch can have moved, which makes no version.
		return s.turn(ctx, now, c.Enabled)
	}

	wasOn := now.Enabled
	now.Latest++
	now.Live, now.Enabled = now.Latest, c.Enabled
	if now.Version, err = s.addVersion(ctx, now.Channel, next.Plain, next.Secrets); err != nil {
		return Configured{}, err
	}
	attrs := map[string]any{"version": now.Live, "fields": strings.Join(next.Changed, ", ")}
	if wasOn != now.Enabled {
		attrs["enabled"] = now.Enabled
	}
	return s.saveChannel(ctx, now, audit.UpdateChannel, attrs)
}

// addVersion stores the settings as version Latest of c.
func (s *Service) addVersion(ctx context.Context, c Channel, plain, secrets map[string]string) (Version, error) {
	revision, err := s.Store.SettingsRevision(ctx)
	if err != nil {
		return Version{}, err
	}
	v := Version{App: c.App, Channel: c.Channel, Number: c.Latest, Revision: revision, CreateTime: s.now(), CreatedBy: author(ctx)}
	if v.Values, err = stored.Seal(s.Secrets, v.Binding(), plain, secrets); err != nil {
		return Version{}, err
	}
	if err := s.Store.AddChannelVersion(ctx, v); err != nil {
		return Version{}, err
	}
	return v, s.Store.PruneChannelVersions(ctx, c.App, c.Channel, KeepVersions)
}

// AddChannel sets up a channel that the app does not have, with settings that
// were checked, in the transaction of ctx.
func (s *Service) AddChannel(ctx context.Context, app string, c notify.Channel, plain, secrets map[string]string, enabled bool) (Configured, error) {
	if err := s.admits(app, c); err != nil {
		return Configured{}, err
	}
	now := s.now()
	revision, err := s.Store.SettingsRevision(ctx)
	if err != nil {
		return Configured{}, err
	}
	row := Channel{App: app, Channel: c, Enabled: enabled, Live: 1, Latest: 1, Revision: revision, CreateTime: now, UpdateTime: now}
	if err := s.Store.AddChannel(ctx, row); err != nil {
		return Configured{}, err
	}
	v, err := s.addVersion(ctx, row, plain, secrets)
	if err != nil {
		return Configured{}, err
	}
	return Configured{Channel: row, Version: v}, audit.Record(ctx, s.Audit, app, audit.CreateChannel, audit.Channel, string(c),
		map[string]any{"version": 1, "enabled": enabled})
}

func (s *Service) saveChannel(ctx context.Context, c Configured, action string, attrs map[string]any) (Configured, error) {
	var err error
	if c.Revision, err = s.Store.SettingsRevision(ctx); err != nil {
		return Configured{}, err
	}
	c.UpdateTime = s.now()
	if err := s.Store.SaveChannel(ctx, c.Channel); err != nil {
		return Configured{}, err
	}
	return c, audit.Record(ctx, s.Audit, c.App, action, audit.Channel, string(c.Channel.Channel), attrs)
}

// usable checks that the channel can send with its version, such as one whose
// secrets were sealed with a key that is gone.
func (s *Service) usable(v Version) error {
	values, err := v.Reveal(s.Secrets)
	switch {
	case errors.Is(err, ErrUnreadable):
		return notify.Invalid("version", "The stored settings of this version cannot be read. Save the channel anew, or go back to another version.")
	case err != nil:
		return notify.Invalid("version", "The stored secrets of this version cannot be opened any more. Save the channel with new ones.")
	}
	return s.Providers.Check(v.Channel, values)
}

// turn turns a channel on or off.
func (s *Service) turn(ctx context.Context, c Configured, on bool) (Configured, error) {
	if c.Enabled == on {
		return c, nil
	}
	action := audit.DisableChannel
	if on {
		action = audit.EnableChannel
		if err := s.admits(c.App, c.Channel.Channel); err != nil {
			return Configured{}, err
		}
		if err := s.usable(c.Version); err != nil {
			return Configured{}, err
		}
	}
	c.Enabled = on
	return s.saveChannel(ctx, c, action, map[string]any{"version": c.Live})
}

// SaveChannel saves the settings of a channel.
func (s *Service) SaveChannel(ctx context.Context, c SaveChannel) (Configured, error) {
	return changed(ctx, s, s.useCases().saveChannel, c)
}

// SwitchChannel turns a channel on or off. Its settings stay.
type SwitchChannel struct {
	App     string
	Channel notify.Channel
	On      bool
}

type switchChannel struct{ s *Service }

func (h switchChannel) Handle(ctx context.Context, c SwitchChannel) (Configured, error) {
	now, err := h.s.changeChannel(ctx, c.App, c.Channel)
	if err != nil {
		return Configured{}, err
	}
	return h.s.turn(ctx, now, c.On)
}

func (s *Service) changeChannel(ctx context.Context, app string, c notify.Channel) (Configured, error) {
	if _, err := s.change(ctx, app); err != nil {
		return Configured{}, err
	}
	return s.Store.Channel(ctx, app, c)
}

// SwitchChannel turns a channel on or off.
func (s *Service) SwitchChannel(ctx context.Context, app string, c notify.Channel, on bool) (Configured, error) {
	return changed(ctx, s, s.useCases().switchChannel, SwitchChannel{App: app, Channel: c, On: on})
}

// RollbackChannel makes an earlier version of a channel's settings live again,
// with the secrets that it had.
type RollbackChannel struct {
	App     string
	Channel notify.Channel
	Version int
}

type rollbackChannel struct{ s *Service }

func (h rollbackChannel) Handle(ctx context.Context, c RollbackChannel) (Configured, error) {
	now, err := h.s.changeChannel(ctx, c.App, c.Channel)
	if err != nil {
		return Configured{}, err
	}
	v, err := h.s.Store.ChannelVersion(ctx, c.App, c.Channel, c.Version)
	if err != nil {
		return Configured{}, err
	}
	if v.Number == now.Live {
		return now, nil
	}
	if err := h.s.usable(v); err != nil {
		return Configured{}, err
	}
	from := now.Live
	now.Live, now.Version = v.Number, v
	return h.s.saveChannel(ctx, now, audit.RollbackChannel, map[string]any{"version": now.Live, "previous": from})
}

// RollbackChannel makes an earlier version live again.
func (s *Service) RollbackChannel(ctx context.Context, app string, c notify.Channel, version int) (Configured, error) {
	return changed(ctx, s, s.useCases().rollbackChannel, RollbackChannel{App: app, Channel: c, Version: version})
}

// DeleteChannel deletes a channel with all versions of its settings.
type DeleteChannel struct {
	App     string
	Channel notify.Channel
}

type deleteChannel struct{ s *Service }

func (h deleteChannel) Handle(ctx context.Context, c DeleteChannel) (struct{}, error) {
	now, err := h.s.changeChannel(ctx, c.App, c.Channel)
	if err != nil {
		return struct{}{}, err
	}
	if err := h.s.Store.DeleteChannel(ctx, c.App, c.Channel); err != nil {
		return struct{}{}, err
	}
	return struct{}{}, audit.Record(ctx, h.s.Audit, c.App, audit.DeleteChannel, audit.Channel, string(c.Channel), map[string]any{"version": now.Live})
}

// DeleteChannel deletes a channel.
func (s *Service) DeleteChannel(ctx context.Context, app string, c notify.Channel) error {
	_, err := changed(ctx, s, s.useCases().deleteChannel, DeleteChannel{App: app, Channel: c})
	return err
}

// Channels lists the channels that an app has set up.
func (s *Service) Channels(ctx context.Context, app string) ([]Configured, error) {
	if _, err := s.Store.App(ctx, app); err != nil {
		return nil, err
	}
	return s.Store.Channels(ctx, app)
}

// Channel returns a channel that an app has set up.
func (s *Service) Channel(ctx context.Context, app string, c notify.Channel) (Configured, error) {
	if _, err := s.Store.App(ctx, app); err != nil {
		return Configured{}, err
	}
	return s.Store.Channel(ctx, app, c)
}

// ChannelVersions lists the versions of a channel that are kept, the newest
// first, with the channel.
func (s *Service) ChannelVersions(ctx context.Context, app string, c notify.Channel) (Configured, []Version, error) {
	now, err := s.Channel(ctx, app, c)
	if err != nil {
		return now, nil, err
	}
	list, err := s.Store.ChannelVersions(ctx, app, c)
	return now, list, err
}
