package rpc

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	adminv1 "github.com/luminyra/bell/api/gen/go/bell/admin/v1"
	bellv1 "github.com/luminyra/bell/api/gen/go/bell/v1"
	"github.com/luminyra/bell/internal/application/catalog"
	"github.com/luminyra/bell/internal/application/console"
	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/application/settings"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/wake"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Admin implements AdminService. The middleware has let in only operators
// whose roles allow the method; see Operators.
type Admin struct {
	adminv1.UnimplementedAdminServiceServer
	Console       *console.Service
	Notifications *notifications.Service
	Catalog       *catalog.Service
	Settings      *settings.Service
}

func (s *Admin) GetOperator(ctx context.Context, _ *adminv1.GetOperatorRequest) (*adminv1.Operator, error) {
	op := operatorOf(ctx)
	return &adminv1.Operator{UserId: op.ID, Name: op.Name, Admin: op.Admin}, nil
}

// self returns the caller as a user of the console's app.
func (s *Admin) self(ctx context.Context) notifications.User {
	return notifications.User{App: s.Settings.ConsoleApp, ID: operatorOf(ctx).ID}
}

func (s *Admin) ListMyInbox(ctx context.Context, r *adminv1.ListMyInboxRequest) (*adminv1.ListMyInboxResponse, error) {
	after, err := cursorOf(r.GetPageToken())
	if err != nil {
		return nil, err
	}
	page, err := s.Notifications.Inbox(ctx, s.self(ctx), int(r.GetPageSize()), after, r.GetUnreadOnly())
	if err != nil {
		return nil, err
	}
	out := &adminv1.ListMyInboxResponse{NextPageToken: pageToken(page.Next), UnreadCount: page.Unread}
	for _, it := range page.Items {
		out.Items = append(out.Items, inboxItem(it))
	}
	return out, nil
}

func (s *Admin) MarkMyInboxRead(ctx context.Context, r *adminv1.MarkMyInboxReadRequest) (*adminv1.MarkMyInboxReadResponse, error) {
	n, err := s.Notifications.MarkRead(ctx, s.self(ctx), r.GetIds())
	if err != nil {
		return nil, err
	}
	return &adminv1.MarkMyInboxReadResponse{UnreadCount: n}, nil
}

func (s *Admin) GetMyNotices(ctx context.Context, _ *adminv1.GetMyNoticesRequest) (*adminv1.MyNotices, error) {
	n, err := s.Notifications.Notices(ctx, s.self(ctx))
	return s.notices(n), err
}

func (s *Admin) SetMyNotices(ctx context.Context, r *adminv1.SetMyNoticesRequest) (*adminv1.MyNotices, error) {
	n, err := s.Notifications.SetNotices(ctx, s.self(ctx), notifications.Notices{Email: r.GetEmail(), Push: r.GetPush()})
	return s.notices(n), err
}

func (s *Admin) notices(n notifications.Notices) *adminv1.MyNotices {
	out := &adminv1.MyNotices{Email: n.Email, Push: n.Push}
	app, _ := s.Notifications.Apps.App(s.Settings.ConsoleApp)
	if app.Email {
		out.Channels = append(out.Channels, channels[notify.Email])
	}
	if app.Push {
		out.Channels = append(out.Channels, channels[notify.Push])
	}
	return out
}

func (s *Admin) GetOverview(ctx context.Context, r *adminv1.GetOverviewRequest) (*adminv1.Overview, error) {
	o, err := s.Console.Overview(ctx, r.GetAppId(), int(r.GetHours()))
	if err != nil {
		return nil, err
	}
	out := &adminv1.Overview{Since: timestamp(o.Since), Accepted: o.Accepted, Unplanned: o.Unplanned}
	for _, c := range notify.Channels {
		if x, ok := o.Channels[c]; ok {
			out.Channels = append(out.Channels, &adminv1.ChannelCount{Channel: channels[c], Sent: x.Sent, Failed: x.Failed, Pending: x.Pending, NotSent: x.NotSent})
		}
	}
	for _, f := range o.Failures {
		out.Failures = append(out.Failures, &adminv1.FailureCount{AppId: f.App, Channel: channels[f.Channel], Reason: f.Reason, Count: f.Count})
	}
	return out, nil
}

// clean refuses NUL characters, which PostgreSQL cannot take.
func clean(fields map[string]string) error {
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		if strings.ContainsRune(fields[name], 0) {
			return notify.Invalid(name, "The value must not hold NUL characters.")
		}
	}
	return nil
}

func at(t *timestamppb.Timestamp) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.AsTime()
}

// one returns the key of v in m, or an error about field when v is set and
// unknown.
func one[K ~string, V comparable](m map[K]V, field string, v V) (K, error) {
	var none V
	if v == none {
		return "", nil
	}
	for k, x := range m {
		if x == v {
			return k, nil
		}
	}
	return "", notify.Invalid(field, "The value is unknown.")
}

func (s *Admin) SearchNotifications(ctx context.Context, r *adminv1.SearchNotificationsRequest) (*adminv1.SearchNotificationsResponse, error) {
	if err := clean(map[string]string{"recipient": r.GetRecipient(), "template": r.GetTemplate()}); err != nil {
		return nil, err
	}
	q := console.Search{
		App: r.GetAppId(), Recipient: strings.TrimSpace(r.GetRecipient()), Template: strings.TrimSpace(r.GetTemplate()),
		Since: at(r.GetSince()), Until: at(r.GetUntil()), Limit: int(r.GetPageSize()),
	}
	var err error
	if q.State, err = one(states, "state", r.GetState()); err != nil {
		return nil, err
	}
	if q.Channel, err = one(channels, "channel", r.GetChannel()); err != nil {
		return nil, err
	}
	if q.DeliveryState, err = one(deliveryStates, "delivery_state", r.GetDeliveryState()); err != nil {
		return nil, err
	}
	if q.Before, err = cursorOf(r.GetPageToken()); err != nil {
		return nil, err
	}
	page, err := s.Console.Search(ctx, q)
	if err != nil {
		return nil, err
	}
	out := &adminv1.SearchNotificationsResponse{NextPageToken: pageToken(page.Next)}
	for _, n := range page.Notifications {
		view := s.notification(ctx, n)
		view.Notification.Data, view.DataHidden = nil, false
		out.Notifications = append(out.Notifications, view)
	}
	return out, nil
}

// notification returns n as the operator of ctx may see it.
func (s *Admin) notification(ctx context.Context, n notify.Notification) *adminv1.Notification {
	view := notificationOf(n) // with the addresses of its deliveries masked
	out := &adminv1.Notification{AppId: n.App, Notification: view}
	now := time.Now()
	for _, d := range n.Deliveries {
		if d.Resendable(n, now) {
			out.Resendable = append(out.Resendable, d.ID())
		}
	}
	if operatorOf(ctx).Admin {
		for i, d := range n.Deliveries {
			view.Deliveries[i].Address = d.Address
		}
	} else {
		maskRecipient(view.Recipient)
		view.IdempotencyKey = ""
		addresses := addressesOf(n)
		for _, d := range view.Deliveries {
			d.Error = maskText(d.Error, addresses)
		}
		out.DataHidden = len(n.Data) > 0
	}
	if c := s.Catalog.Category(n.App, n.Category); (c.Required || c.Name == "" || n.Confidential()) && len(n.Data) > 0 {
		// A sign-in code lets whoever reads it in, for as long as it lasts.
		// A category that the app has no more may have been
		// required.
		out.DataHidden = true
	}
	if out.DataHidden {
		view.Data = map[string]string{}
		for k := range n.Data {
			view.Data[k] = ""
		}
	}
	return out
}

func (s *Admin) GetNotification(ctx context.Context, r *adminv1.GetNotificationRequest) (*adminv1.Notification, error) {
	n, err := s.Notifications.Find(ctx, r.GetId())
	if err != nil {
		return nil, err
	}
	return s.notification(ctx, n), nil
}

func (s *Admin) ResendDelivery(ctx context.Context, r *adminv1.ResendDeliveryRequest) (*adminv1.ResendDeliveryResponse, error) {
	sent, err := s.Notifications.Resend(ctx, r.GetId())
	if err != nil {
		return nil, err
	}
	return &adminv1.ResendDeliveryResponse{Notification: s.notification(ctx, sent.Notification), DeliveryId: sent.NewID, Duplicate: sent.Duplicate}, nil
}

func (s *Admin) ListBuiltinTemplates(context.Context, *adminv1.ListBuiltinTemplatesRequest) (*adminv1.ListBuiltinTemplatesResponse, error) {
	definitions := s.Catalog.Builtin.Definitions()
	out := &adminv1.ListBuiltinTemplatesResponse{}
	for _, name := range slices.Sorted(maps.Keys(definitions)) {
		out.Templates = append(out.Templates, &adminv1.BuiltinTemplate{Name: name, Content: contentOf(definitions[name])})
	}
	return out, nil
}

// template returns t for a response, with its problems.
func (s *Admin) template(t catalog.Template, err error) (*bellv1.Template, error) {
	return withProblems(s.Catalog, t, err)
}

// app checks that bell serves the app that a request names.
func (s *Admin) app(ctx context.Context, id string) (string, error) {
	a, err := s.Settings.App(ctx, id)
	return a.ID, err
}

func (s *Admin) ListTemplates(ctx context.Context, r *adminv1.ListTemplatesRequest) (*adminv1.ListTemplatesResponse, error) {
	app, err := s.app(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	list, err := listTemplates(ctx, s.Catalog, app, r.GetPageSize(), r.GetPageToken())
	if err != nil {
		return nil, err
	}
	return &adminv1.ListTemplatesResponse{Templates: list.GetTemplates(), NextPageToken: list.GetNextPageToken()}, nil
}

func (s *Admin) GetTemplate(ctx context.Context, r *adminv1.GetTemplateRequest) (*bellv1.Template, error) {
	app, err := s.app(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	return s.template(s.Catalog.Get(ctx, app, r.GetName()))
}

func (s *Admin) CreateTemplate(ctx context.Context, r *adminv1.CreateTemplateRequest) (*bellv1.Template, error) {
	app, err := s.app(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	content, err := definition(r.GetContent())
	if err != nil {
		return nil, err
	}
	return s.template(s.Catalog.Create(ctx, app, r.GetName(), content))
}

func (s *Admin) UpdateTemplate(ctx context.Context, r *adminv1.UpdateTemplateRequest) (*bellv1.Template, error) {
	app, err := s.app(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	content, err := definition(r.GetContent())
	if err != nil {
		return nil, err
	}
	return s.template(s.Catalog.Update(ctx, app, r.GetName(), r.GetRevision(), content))
}

func (s *Admin) PreviewTemplate(ctx context.Context, r *adminv1.PreviewTemplateRequest) (*bellv1.PreviewTemplateResponse, error) {
	app, err := s.app(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	content, err := definition(r.GetContent())
	if err != nil {
		return nil, err
	}
	return previewTemplate(ctx, s.Catalog, catalog.PreviewTemplate{App: app, Name: r.GetName(), Content: &content, Locale: r.GetLocale(), Data: r.GetData()})
}

func (s *Admin) PublishTemplate(ctx context.Context, r *adminv1.PublishTemplateRequest) (*bellv1.Template, error) {
	app, err := s.app(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	return s.template(s.Catalog.Publish(ctx, app, r.GetName(), r.GetRevision()))
}

func (s *Admin) RollbackTemplate(ctx context.Context, r *adminv1.RollbackTemplateRequest) (*bellv1.Template, error) {
	app, err := s.app(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	return s.template(s.Catalog.Rollback(ctx, app, r.GetName(), int(r.GetVersion())))
}

func (s *Admin) ListTemplateVersions(ctx context.Context, r *adminv1.ListTemplateVersionsRequest) (*adminv1.ListTemplateVersionsResponse, error) {
	app, err := s.app(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	list, err := listVersions(ctx, s.Catalog, app, r.GetName(), r.GetPageSize(), r.GetPageToken())
	if err != nil {
		return nil, err
	}
	return &adminv1.ListTemplateVersionsResponse{Versions: list.GetVersions(), NextPageToken: list.GetNextPageToken()}, nil
}

func (s *Admin) GetTemplateVersion(ctx context.Context, r *adminv1.GetTemplateVersionRequest) (*bellv1.TemplateVersion, error) {
	app, err := s.app(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	return getVersion(ctx, s.Catalog, app, r.GetName(), int(r.GetVersion()))
}

var testStates = map[console.TestState]adminv1.TestState{
	console.TestPending: adminv1.TestState_TEST_STATE_UNKNOWN, console.TestSent: adminv1.TestState_TEST_STATE_SENT,
	console.TestFailed: adminv1.TestState_TEST_STATE_FAILED,
}

func (s *Admin) SendTest(ctx context.Context, r *adminv1.SendTestRequest) (*adminv1.SendTestResponse, error) {
	c, err := one(channels, "channel", r.GetChannel())
	if err != nil {
		return nil, err
	}
	if r.GetVersion() < 0 {
		return nil, notify.Invalid("version", "The version must not be negative.")
	}
	t, err := s.Console.SendTest(ctx, r.GetRequestId(), console.TestRequest{
		App: r.GetAppId(), Name: r.GetName(), Version: int(r.GetVersion()), Revision: r.GetRevision(), Channel: c, Address: r.GetAddress(),
		Locale: r.GetLocale(), Data: r.GetData(),
	})
	if err != nil {
		return nil, err
	}
	return &adminv1.SendTestResponse{State: testStates[t.State], Error: t.Error, ProviderId: t.ProviderID}, nil
}

func (s *Admin) GetPreferences(ctx context.Context, r *adminv1.GetPreferencesRequest) (*bellv1.Preferences, error) {
	app, err := s.app(ctx, r.GetAppId())
	if err != nil {
		return nil, err
	}
	if r.GetUserId() == "" || len(r.GetUserId()) > notifications.MaxUserID {
		return nil, notify.Invalid("user_id", "Name a user.")
	}
	p, err := s.Notifications.Preferences(ctx, notifications.User{App: app, ID: r.GetUserId()})
	if err != nil {
		return nil, err
	}
	return preferences(p), nil
}

func (s *Admin) ListAuditEvents(ctx context.Context, r *adminv1.ListAuditEventsRequest) (*adminv1.ListAuditEventsResponse, error) {
	if r.GetPageSize() < 0 || r.GetPageSize() > 100 {
		return nil, notify.Invalid("page_size", "The page size must be from 0 to 100.")
	}
	if err := clean(map[string]string{"app_id": r.GetAppId(), "actor_id": r.GetActorId(), "action": r.GetAction(), "resource_id": r.GetResourceId()}); err != nil {
		return nil, err
	}
	page, err := s.Console.AuditEvents(ctx, wake.Query{
		Stream: r.GetAppId(), ActorID: strings.TrimSpace(r.GetActorId()), Action: r.GetAction(), ResourceID: strings.TrimSpace(r.GetResourceId()),
		Since: at(r.GetSince()), Until: at(r.GetUntil()), Limit: int(r.GetPageSize()), Cursor: r.GetPageToken(),
	})
	if err != nil {
		return nil, err
	}
	out := &adminv1.ListAuditEventsResponse{NextPageToken: page.Next}
	for _, e := range page.Events {
		event := &adminv1.AuditEvent{
			Id: e.ID, AppId: e.Stream, Time: timestamp(e.OccurredAt), ActorKind: string(e.Actor.Kind), ActorId: e.Actor.ID,
			Action: e.Action, ResourceType: e.Resource.Type, ResourceId: e.Resource.ID, Outcome: string(e.Outcome), Reason: e.Reason,
			Attributes: map[string]string{}, ClientIp: e.Client.IP,
		}
		for k, v := range e.Attrs {
			switch v := v.(type) {
			case string:
				event.Attributes[k] = v
			case json.Number:
				event.Attributes[k] = v.String()
			case bool:
				event.Attributes[k] = strconv.FormatBool(v)
			default:
				event.Attributes[k] = fmt.Sprint(v)
			}
		}
		out.Events = append(out.Events, event)
	}
	return out, nil
}
