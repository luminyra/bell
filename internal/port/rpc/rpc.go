// Package rpc serves bell.v1.NotificationService, for apps' backends with
// bell's keys, bell.v1.TemplateService, with bell's admin keys, and bell.v1.InboxService, for users with ward's access
// tokens, and, when the console is configured, bell.admin.v1.AdminService, for its operators, over gRPC and, through trans's gateway, HTTP/JSON.
package rpc

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	bellv1 "github.com/luminyra/bell/api/gen/go/bell/v1"
	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/dock/httptools"
	"github.com/luminyra/errs"
	"github.com/luminyra/seal"
	"github.com/luminyra/trans"
	"github.com/luminyra/trans/rpc/mw"
	"github.com/luminyra/wake"
	ward "github.com/luminyra/ward/sdk/go"
	"github.com/luminyra/ward/sdk/go/apps"
	"google.golang.org/grpc/metadata"
)

// ErrorDomain qualifies bell's error reasons.
const ErrorDomain trans.Domain = "bell.luminyra.dev"

// UserHeader names, in a call made with a backend key, the user whose inbox
// or preferences the backend reads or changes on their behalf.
const UserHeader = "Bell-User-Id"

var (
	errNoApp       = ErrorDomain.Error(trans.PermissionDenied, "BELL_UNKNOWN_APP", "The token is for no app that bell serves.")
	errNotBackend  = ErrorDomain.Error(trans.PermissionDenied, "BELL_FORBIDDEN", "Only an app's backend, with one of its keys, may do that.")
	errNotAdmin    = ErrorDomain.Error(trans.PermissionDenied, "BELL_FORBIDDEN", "Only one of the app's admin keys may do that.")
	errNoUser      = ErrorDomain.Error(trans.InvalidArgument, "BELL_INVALID_ARGUMENT", "Name the user in the Bell-User-Id header.")
	errUnsignedKey = ErrorDomain.Error(trans.Unauthenticated, "BELL_UNAUTHENTICATED", "The key is not one of bell's.")
	errManyUsers   = ErrorDomain.Error(trans.InvalidArgument, "BELL_INVALID_ARGUMENT", "A call names one user at most.")
)

// answers are the codes that bell answers its domain errors with, by their BELL_
// code. An error that is not among them is a failure of bell's.
var answers = map[string]trans.Code{
	"BELL_NOT_FOUND":        trans.NotFound,
	"BELL_UNKNOWN_TEMPLATE": trans.NotFound,
	"BELL_INVALID_ARGUMENT": trans.InvalidArgument,
	"BELL_INTERNAL_ADDRESS": trans.InvalidArgument,
	"BELL_TEMPLATE_EXISTS":  trans.AlreadyExists,
	"BELL_TEMPLATE_CHANGED": trans.Aborted,
	"BELL_RATE_LIMITED":     trans.ResourceExhausted,
	"BELL_UNKNOWN_APP":      trans.NotFound,
	"BELL_NOT_RESENDABLE":   trans.FailedPrecondition,
	"BELL_USER_DELETED":     trans.FailedPrecondition,
	"BELL_APP_EXISTS":       trans.AlreadyExists,
	"BELL_APP_IN_USE":       trans.FailedPrecondition,
	"BELL_UNKNOWN_CHANNEL":  trans.NotFound,
	"BELL_UNKNOWN_KEY":      trans.NotFound,
	"BELL_SETTINGS_CHANGED": trans.Aborted,
	"BELL_WARD_UNAVAILABLE": trans.Unavailable,
	"BELL_APP_UNUSABLE":     trans.Unavailable,
}

// ToPublic turns bell's domain errors into trans errors, whose reason is the
// error's BELL_ code and whose message is its public one. Other errors pass,
// and trans hides them.
var ToPublic = ErrorDomain.MapCodes(answers)

// Refused reports whether err is an answer to what the caller asked, such as for
// something that is not there, rather than a failure of bell's or of what it
// depends on: the classifier of writ.RefusedWhen, for the log and the traces.
// It goes by bell's own code alone, not by the status of a call that bell made:
// that ward refuses bell's key is not the caller's doing. An error that nobody
// listed is a failure.
func Refused(err error) bool {
	if notify.Moot(err) {
		return true
	}
	reason, _ := errs.Code.Outer(err)
	code, ok := answers[reason]
	return ok && code != trans.Unavailable
}

// Auth authenticates calls: an app's backend by one of the app's keys, a
// user by ward's access token, or by the Identity-* headers that a gateway
// signed, when Verifier has gateway secrets.
type Auth struct {
	// Apps knows the apps that bell serves, and their keys.
	Apps Apps
	// Verifier checks the access tokens of their users and, with gateway
	// secrets, the signed identity headers.
	Verifier Verifier
}

// Apps are the apps that bell serves now, as *live.Settings knows them.
type Apps interface {
	Serves(app string) bool
	// Key returns the app whose key has the digest, and whether the key may
	// edit its templates.
	Key(digest string) (app string, admin, ok bool)
}

// Verifier authenticates a user, as *apps.Verifier does.
type Verifier interface {
	Authenticate(ctx context.Context, authorization string) (context.Context, error)
}

// ForwardHeaders are the headers that the HTTP gateway passes on to the
// RPCs: a gateway's signed identity, the user a backend acts for, and that an
// operator's call came over MCP, from which client.
var ForwardHeaders = append(slices.Clone(ward.GatewayHeaders), UserHeader, httptools.HeaderVia, httptools.HeaderClient)

type backendKey struct{}

// backend is an app's backend, with the user it acts for, if any.
type backend struct {
	app, user string
	// admin says that the key may edit the app's templates.
	admin bool
}

// backend returns the backend of a key. It is looked up by its digest, which
// tells whoever measures the time nothing about the keys.
func (a *Auth) backend(key string) (backend, bool) {
	app, admin, ok := a.Apps.Key(apps.KeyDigest(key))
	return backend{app: app, admin: admin}, ok
}

// Authenticate fits mw.Authenticate.
func (a *Auth) Authenticate(ctx context.Context, authorization string) (context.Context, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	if token, ok := strings.CutPrefix(authorization, "Bearer "); ok && strings.HasPrefix(token, "bk_") {
		b, ok := a.backend(token)
		if !ok {
			return ctx, errUnsignedKey
		}
		users := md.Get(UserHeader)
		if len(users) > 1 {
			return ctx, errManyUsers
		}
		b.user = strings.Join(users, "")
		if b.admin {
			// What an admin key changes is recorded as the app's doing.
			ctx = wake.WithOrigin(ctx, wake.Origin{Actor: wake.ServiceActor(b.app), Client: wake.Client{IP: mw.PeerIP(ctx)}})
		}
		return context.WithValue(ctx, backendKey{}, b), nil
	}
	verified, err := a.Verifier.Authenticate(ctx, authorization)
	if errors.Is(err, apps.ErrNotServed) {
		err = fmt.Errorf("%w: %w", errNoApp, err)
	}
	return verified, err
}

// Authorize fits mw.Authorize: a backend may call any method that its app's
// key lets it, which the methods check; a user needs the scopes.
func (a *Auth) Authorize(ctx context.Context, scopes ...string) error {
	if _, ok := ctx.Value(backendKey{}).(backend); ok {
		return nil
	}
	return seal.RequireScopes(ctx, scopes...)
}

// Backend returns the app of a call made with a backend key.
func (a *Auth) Backend(ctx context.Context) (string, error) {
	b, ok := ctx.Value(backendKey{}).(backend)
	if !ok {
		return "", errNotBackend
	}
	return b.app, nil
}

// Admin returns the app of a call made with an admin key.
func (a *Auth) Admin(ctx context.Context) (string, error) {
	b, ok := ctx.Value(backendKey{}).(backend)
	if !ok || !b.admin {
		return "", errNotAdmin
	}
	return b.app, nil
}

// User returns the user of a call: the signed-in user, or the one a backend
// names.
func (a *Auth) User(ctx context.Context) (notifications.User, error) {
	if b, ok := ctx.Value(backendKey{}).(backend); ok {
		if b.user == "" || len(b.user) > notifications.MaxUserID {
			return notifications.User{}, errNoUser
		}
		return notifications.User{App: b.app, ID: b.user}, nil
	}
	id, ok := ward.FromContext(ctx)
	if !ok || !a.Apps.Serves(id.AppID) {
		return notifications.User{}, errNoApp
	}
	return notifications.User{App: id.AppID, ID: id.UserID}, nil
}

// Middleware returns the server's middleware: authentication, the request
// log, authorization and the error mapping. operators, when not nil, has its
// own for AdminService, whose credentials work nowhere else and which takes
// no others.
func Middleware(auth *Auth, operators *Operators, logger *slog.Logger) []mw.Server {
	apps := []mw.Server{
		mw.Authenticate(auth.Authenticate),
		mw.Log(logger, mw.LogConfig{}),
		mw.Authorize(auth.Authorize),
		mw.MapErrors(ToPublic),
	}
	if operators == nil {
		return apps
	}
	return []mw.Server{mw.UnaryService(adminPrefix, operators.middleware(logger), apps, errNotOperator)}
}

// Notifications implements NotificationService.
type Notifications struct {
	bellv1.UnimplementedNotificationServiceServer
	Service *notifications.Service
	Auth    *Auth
}

func (s *Notifications) Send(ctx context.Context, r *bellv1.SendRequest) (*bellv1.SendResponse, error) {
	app, err := s.Auth.Backend(ctx)
	if err != nil {
		return nil, err
	}
	n, duplicate, err := s.Service.Send(ctx, app, draft(r))
	if err != nil {
		return nil, err
	}
	return &bellv1.SendResponse{Notification: notificationOf(n), Duplicate: duplicate}, nil
}

func (s *Notifications) GetNotification(ctx context.Context, r *bellv1.GetNotificationRequest) (*bellv1.Notification, error) {
	app, err := s.Auth.Backend(ctx)
	if err != nil {
		return nil, err
	}
	n, err := s.Service.Get(ctx, app, r.GetId())
	if err != nil {
		return nil, err
	}
	return notificationOf(n), nil
}

// Inbox implements InboxService.
type Inbox struct {
	bellv1.UnimplementedInboxServiceServer
	Service *notifications.Service
	Auth    *Auth
}

func (s *Inbox) ListInbox(ctx context.Context, r *bellv1.ListInboxRequest) (*bellv1.ListInboxResponse, error) {
	u, err := s.Auth.User(ctx)
	if err != nil {
		return nil, err
	}
	after, err := cursorOf(r.GetPageToken())
	if err != nil {
		return nil, err
	}
	page, err := s.Service.Inbox(ctx, u, int(r.GetPageSize()), after, r.GetUnreadOnly())
	if err != nil {
		return nil, err
	}
	out := &bellv1.ListInboxResponse{NextPageToken: pageToken(page.Next), UnreadCount: page.Unread}
	for _, it := range page.Items {
		out.Items = append(out.Items, inboxItem(it))
	}
	return out, nil
}

func (s *Inbox) GetUnreadCount(ctx context.Context, _ *bellv1.GetUnreadCountRequest) (*bellv1.GetUnreadCountResponse, error) {
	u, err := s.Auth.User(ctx)
	if err != nil {
		return nil, err
	}
	n, err := s.Service.Unread(ctx, u)
	return &bellv1.GetUnreadCountResponse{UnreadCount: n}, err
}

func (s *Inbox) MarkRead(ctx context.Context, r *bellv1.MarkReadRequest) (*bellv1.GetUnreadCountResponse, error) {
	u, err := s.Auth.User(ctx)
	if err != nil {
		return nil, err
	}
	n, err := s.Service.MarkRead(ctx, u, r.GetIds())
	if err != nil {
		return nil, err
	}
	return &bellv1.GetUnreadCountResponse{UnreadCount: n}, nil
}

func (s *Inbox) MarkAllRead(ctx context.Context, r *bellv1.MarkAllReadRequest) (*bellv1.GetUnreadCountResponse, error) {
	u, err := s.Auth.User(ctx)
	if err != nil {
		return nil, err
	}
	var before time.Time
	if r.GetBefore() != nil {
		before = r.GetBefore().AsTime()
	}
	n, err := s.Service.MarkAllRead(ctx, u, before)
	if err != nil {
		return nil, err
	}
	return &bellv1.GetUnreadCountResponse{UnreadCount: n}, nil
}

func (s *Inbox) GetPreferences(ctx context.Context, _ *bellv1.GetPreferencesRequest) (*bellv1.Preferences, error) {
	u, err := s.Auth.User(ctx)
	if err != nil {
		return nil, err
	}
	p, err := s.Service.Preferences(ctx, u)
	if err != nil {
		return nil, err
	}
	return preferences(p), nil
}

func (s *Inbox) UpdatePreferences(ctx context.Context, r *bellv1.UpdatePreferencesRequest) (*bellv1.Preferences, error) {
	u, err := s.Auth.User(ctx)
	if err != nil {
		return nil, err
	}
	p, err := s.Service.SetPreferences(ctx, u, preferencesOf(r.GetPreferences()))
	if err != nil {
		return nil, err
	}
	return preferences(p), nil
}
