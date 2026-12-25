package rpc

import (
	"context"
	"sync"
	"time"

	adminv1 "github.com/luminyra/bell/api/gen/go/bell/admin/v1"
	bellv1 "github.com/luminyra/bell/api/gen/go/bell/v1"
	"github.com/luminyra/bell/internal/application/console"
	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/application/settings"
	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/conf/stored"
)

// The methods of AdminService about the apps, their keys and their channels.
// None of them returns a secret, but for CreateAppKey the key that it made.

func (s *Admin) view(a settings.App, name string, refused bool) *adminv1.App {
	out := &adminv1.App{AppId: a.ID, Name: name, DefaultLocale: a.DefaultLocale, Enabled: a.Enabled, Operators: a.ID == s.Settings.ConsoleApp, WardKeyRefused: refused}
	if a.Problem != nil {
		out.Problem, out.Stopped = console.Problem(a.Problem), a.DefaultLocale == ""
	}
	own := map[string]templates.Category{}
	for _, c := range a.Categories {
		own[c.Name] = c
	}
	for _, c := range s.Catalog.Builtin.Categories() {
		if mine, ok := own[c.Name]; ok {
			c = mine
			delete(own, c.Name)
		}
		out.Categories = append(out.Categories, &adminv1.Category{Name: c.Name, Required: c.Required, Builtin: true})
	}
	for _, c := range a.Categories {
		if _, ok := own[c.Name]; ok {
			out.Categories = append(out.Categories, &adminv1.Category{Name: c.Name, Required: c.Required})
		}
	}
	return out
}

// inUse returns a with the settings that bell uses in place of those that it
// cannot read, for an operator to save anew. Without any it has none.
func (s *Admin) inUse(a settings.App) settings.App {
	if a.Problem == nil {
		return a
	}
	a.DefaultLocale, a.Categories, a.Limits = "", nil, nil
	if s.Console.Live != nil {
		if now, ok := s.Console.Live.InUse(a.ID); ok {
			a.DefaultLocale, a.Categories, a.Limits = now.DefaultLocale, now.Categories, now.Limits
		}
	}
	return a
}

func (s *Admin) appSettings(ctx context.Context, a settings.App, err error) (*adminv1.AppSettings, error) {
	if err != nil {
		return nil, err
	}
	a = s.inUse(a)
	refused := s.Settings.WardKeyRefused(ctx, a)
	out := &adminv1.AppSettings{
		App: s.view(a, s.Settings.Names(ctx, a.ID)[a.ID], refused), Revision: a.Revision, WardKeyHint: a.WardKeyHint,
		CreateTime: timestamp(a.CreateTime), UpdateTime: timestamp(a.UpdateTime),
	}
	if a.WardKey != "" {
		if _, err := a.OpenWardKey(s.Settings.Secrets); err != nil {
			out.WardKeyProblem = console.Problem(stored.ErrSealed)
		}
	}
	if refused {
		out.WardKeyProblem = "ward refuses this key: it was revoked, or is of another app. Until there is another, bell looks up none of the app's users, and what waits for an operator is not told. Set a new one."
	}
	for _, c := range a.Categories {
		out.Categories = append(out.Categories, &adminv1.Category{Name: c.Name, Required: c.Required})
	}
	for _, l := range a.Limits {
		out.Limits = append(out.Limits, &adminv1.AppLimit{Channel: channels[l.Channel], Per: l.Per, Limit: number(l.Limit), WindowSeconds: int64(l.Window / time.Second)})
	}
	return out, nil
}

func (s *Admin) ListApps(ctx context.Context, _ *adminv1.ListAppsRequest) (*adminv1.ListAppsResponse, error) {
	apps, err := s.Settings.Apps(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(apps))
	for i, a := range apps {
		ids[i] = a.ID
	}
	names := s.Settings.Names(ctx, ids...)
	refused := make([]bool, len(apps))
	var asking sync.WaitGroup
	for i, a := range apps {
		asking.Go(func() { refused[i] = s.Settings.WardKeyRefused(ctx, a) })
	}
	asking.Wait()
	out := &adminv1.ListAppsResponse{}
	for i, a := range apps {
		out.Apps = append(out.Apps, s.view(s.inUse(a), names[a.ID], refused[i]))
	}
	return out, nil
}

func (s *Admin) GetApp(ctx context.Context, r *adminv1.GetAppRequest) (*adminv1.AppSettings, error) {
	a, err := s.Settings.App(ctx, r.GetAppId())
	return s.appSettings(ctx, a, err)
}

func (s *Admin) CreateApp(ctx context.Context, r *adminv1.CreateAppRequest) (*adminv1.AppSettings, error) {
	a, err := s.Settings.CreateApp(ctx, settings.CreateApp{App: r.GetAppId(), DefaultLocale: r.GetDefaultLocale()})
	return s.appSettings(ctx, a, err)
}

func (s *Admin) UpdateApp(ctx context.Context, r *adminv1.UpdateAppRequest) (*adminv1.AppSettings, error) {
	c := settings.UpdateApp{App: r.GetAppId(), Revision: r.GetRevision(), Enabled: r.GetEnabled(), DefaultLocale: r.GetDefaultLocale()}
	for _, x := range r.GetCategories() {
		c.Categories = append(c.Categories, templates.Category{Name: x.GetName(), Required: x.GetRequired()})
	}
	for _, x := range r.GetLimits() {
		channel, err := one(channels, "limits", x.GetChannel())
		if err != nil {
			return nil, err
		}
		window := min(max(x.GetWindowSeconds(), 0), int64((365*24*time.Hour)/time.Second)) // which Validate refuses.
		c.Limits = append(c.Limits, settings.Limit{Channel: channel, Per: x.GetPer(), Limit: int(x.GetLimit()), Window: time.Duration(window) * time.Second})
	}
	a, err := s.Settings.UpdateApp(ctx, c)
	return s.appSettings(ctx, a, err)
}

func (s *Admin) SetWardKey(ctx context.Context, r *adminv1.SetWardKeyRequest) (*adminv1.AppSettings, error) {
	a, err := s.Settings.SetWardKey(ctx, settings.SetWardKey{App: r.GetAppId(), Key: r.GetKey()})
	return s.appSettings(ctx, a, err)
}

func (s *Admin) DeleteApp(ctx context.Context, r *adminv1.DeleteAppRequest) (*adminv1.DeleteAppResponse, error) {
	err := s.Settings.DeleteApp(ctx, r.GetAppId())
	return &adminv1.DeleteAppResponse{}, err
}

func keyOf(k settings.Key) *adminv1.AppKey {
	return &adminv1.AppKey{KeyId: k.ID, Name: k.Name, Hint: k.Hint, Admin: k.Admin, CreateTime: timestamp(k.CreateTime), CreatedBy: k.CreatedBy}
}

func (s *Admin) ListAppKeys(ctx context.Context, r *adminv1.ListAppKeysRequest) (*adminv1.ListAppKeysResponse, error) {
	keys, err := s.Settings.Keys(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	out := &adminv1.ListAppKeysResponse{}
	for _, k := range keys {
		out.Keys = append(out.Keys, keyOf(k))
	}
	return out, nil
}

func (s *Admin) CreateAppKey(ctx context.Context, r *adminv1.CreateAppKeyRequest) (*adminv1.CreateAppKeyResponse, error) {
	k, err := s.Settings.CreateKey(ctx, settings.CreateKey{App: r.GetAppId(), Name: r.GetName(), Admin: r.GetAdmin()})
	if err != nil {
		return nil, err
	}
	return &adminv1.CreateAppKeyResponse{Key: keyOf(k.Key), Secret: k.Secret}, nil
}

func (s *Admin) RevokeAppKey(ctx context.Context, r *adminv1.RevokeAppKeyRequest) (*adminv1.RevokeAppKeyResponse, error) {
	err := s.Settings.RevokeKey(ctx, r.GetAppId(), r.GetKeyId())
	return &adminv1.RevokeAppKeyResponse{}, err
}

var setups = map[console.Setup]adminv1.ChannelSetup{
	console.On: adminv1.ChannelSetup_CHANNEL_SETUP_ON, console.Disabled: adminv1.ChannelSetup_CHANNEL_SETUP_DISABLED,
	console.Absent: adminv1.ChannelSetup_CHANNEL_SETUP_ABSENT,
}

func (s *Admin) ListChannels(ctx context.Context, r *adminv1.ListChannelsRequest) (*adminv1.ListChannelsResponse, error) {
	list, err := s.Console.Channels(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	out := &adminv1.ListChannelsResponse{}
	for _, c := range list {
		status := &adminv1.ChannelStatus{
			Channel: channels[c.Channel], Setup: setups[c.Setup], Providers: c.Providers, Sender: c.Sender, People: c.People, Groups: c.Groups,
			Countries: c.Countries, Sent: c.Sent, Failed: c.Failed, Pending: c.Pending,
			LastSentTime: timestamp(c.LastSent), LastFailedTime: timestamp(c.LastFailed), LastFailure: c.LastFailure, LastError: c.LastError,
			Version: number(c.Version), Problem: c.Problem, VersionInUse: number(c.InUse), UpdateTime: timestamp(c.UpdateTime),
		}
		if !operatorOf(ctx).Admin {
			status.LastError = maskText(c.LastError, addressForms(c.LastAddress))
		}
		for _, l := range c.Limits {
			status.Limits = append(status.Limits, &adminv1.ChannelLimit{Per: l.Per, Limit: number(l.Limit), WindowSeconds: int64(l.Window / time.Second)})
		}
		out.Channels = append(out.Channels, status)
	}
	return out, nil
}

// channel returns the channel that a request names.
func channel(c bellv1.Channel) (notify.Channel, error) {
	out, err := one(channels, "channel", c)
	if err == nil && out == "" {
		err = notify.Invalid("channel", "Name a channel.")
	}
	return out, err
}

func (s *Admin) channelSettings(c settings.Configured, err error) (*adminv1.ChannelSettings, error) {
	if err != nil {
		return nil, err
	}
	out := &adminv1.ChannelSettings{
		Channel: channels[c.Channel.Channel], Enabled: c.Enabled, Revision: c.Revision, Version: number(c.Live), LatestVersion: number(c.Latest),
		Settings: c.Version.Plain, SecretHints: c.Version.Hints, CreateTime: timestamp(c.CreateTime), UpdateTime: timestamp(c.UpdateTime),
	}
	if _, problem := s.Console.Problem(c); problem != nil {
		out.Problem = console.Problem(problem)
	}
	return out, nil
}

func (s *Admin) GetChannel(ctx context.Context, r *adminv1.GetChannelRequest) (*adminv1.ChannelSettings, error) {
	c, err := channel(r.GetChannel())
	if err != nil {
		return nil, err
	}
	return s.channelSettings(s.Settings.Channel(ctx, r.GetAppId(), c))
}

func (s *Admin) SaveChannel(ctx context.Context, r *adminv1.SaveChannelRequest) (*adminv1.ChannelSettings, error) {
	c, err := channel(r.GetChannel())
	if err != nil {
		return nil, err
	}
	return s.channelSettings(s.Settings.SaveChannel(ctx, settings.SaveChannel{
		App: r.GetAppId(), Channel: c, Revision: r.GetRevision(), Enabled: r.GetEnabled(), Settings: r.GetSettings(), Secrets: r.GetSecrets(),
		Keep: r.GetKeepSecrets(),
	}))
}

func (s *Admin) turn(ctx context.Context, app string, c bellv1.Channel, on bool) (*adminv1.ChannelSettings, error) {
	name, err := channel(c)
	if err != nil {
		return nil, err
	}
	return s.channelSettings(s.Settings.SwitchChannel(ctx, app, name, on))
}

func (s *Admin) EnableChannel(ctx context.Context, r *adminv1.EnableChannelRequest) (*adminv1.ChannelSettings, error) {
	return s.turn(ctx, r.GetAppId(), r.GetChannel(), true)
}

func (s *Admin) DisableChannel(ctx context.Context, r *adminv1.DisableChannelRequest) (*adminv1.ChannelSettings, error) {
	return s.turn(ctx, r.GetAppId(), r.GetChannel(), false)
}

func (s *Admin) RollbackChannel(ctx context.Context, r *adminv1.RollbackChannelRequest) (*adminv1.ChannelSettings, error) {
	c, err := channel(r.GetChannel())
	if err != nil {
		return nil, err
	}
	return s.channelSettings(s.Settings.RollbackChannel(ctx, r.GetAppId(), c, int(r.GetVersion())))
}

func (s *Admin) DeleteChannel(ctx context.Context, r *adminv1.DeleteChannelRequest) (*adminv1.DeleteChannelResponse, error) {
	c, err := channel(r.GetChannel())
	if err != nil {
		return nil, err
	}
	if err := s.Settings.DeleteChannel(ctx, r.GetAppId(), c); err != nil {
		return nil, err
	}
	return &adminv1.DeleteChannelResponse{}, nil
}

func (s *Admin) ListChannelVersions(ctx context.Context, r *adminv1.ListChannelVersionsRequest) (*adminv1.ListChannelVersionsResponse, error) {
	c, err := channel(r.GetChannel())
	if err != nil {
		return nil, err
	}
	now, versions, err := s.Settings.ChannelVersions(ctx, r.GetAppId(), c)
	if err != nil {
		return nil, err
	}
	out := &adminv1.ListChannelVersionsResponse{}
	for _, v := range versions {
		problem := ""
		if v.Problem != nil {
			problem = console.Problem(v.Problem)
		}
		out.Versions = append(out.Versions, &adminv1.ChannelVersion{
			Problem: problem,
			Version: number(v.Number), Live: v.Number == now.Live, Settings: v.Plain, SecretHints: v.Hints,
			CreateTime: timestamp(v.CreateTime), CreatedBy: v.CreatedBy,
		})
	}
	return out, nil
}

func (s *Admin) TestChannel(ctx context.Context, r *adminv1.TestChannelRequest) (*adminv1.SendTestResponse, error) {
	c, err := channel(r.GetChannel())
	if err != nil {
		return nil, err
	}
	test := console.ChannelTest{App: r.GetAppId(), Channel: c, Address: r.GetAddress(), Locale: r.GetLocale(), Template: r.GetTemplate()}
	for _, p := range r.GetParams() {
		test.Params = append(test.Params, notifications.Param{Name: p.GetName(), Value: p.GetValue()})
	}
	values := map[string]string{"address": test.Address, "template": test.Template}
	for _, p := range test.Params {
		values["params"] += p.Name + p.Value
	}
	if err := clean(values); err != nil {
		return nil, err
	}
	t, err := s.Console.TestChannel(ctx, r.GetRequestId(), test)
	if err != nil {
		return nil, err
	}
	return &adminv1.SendTestResponse{State: testStates[t.State], Error: t.Error, ProviderId: t.ProviderID}, nil
}
