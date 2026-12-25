package rpc

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/luminyra/trans"
	"github.com/luminyra/trans/rpc/mw"
	"github.com/luminyra/wake"
	ward "github.com/luminyra/ward/sdk"
	"google.golang.org/grpc"
)

// adminPrefix begins the methods of AdminService, which only operators call.
const adminPrefix = "/bell.admin.v1.AdminService/"

// adminCalls are the calls of AdminService that run at once, and adminTimeout
// how long each may take.
const (
	adminCalls   = 6
	adminTimeout = 30 * time.Second
)

var (
	errBusy        = ErrorDomain.Error(trans.Unavailable, "BELL_BUSY", "The console is busy. Try again.")
	errNotOperator = ErrorDomain.Error(trans.PermissionDenied, "BELL_FORBIDDEN", "You need one of the console's roles, which ward gives.")
	errViewerOnly  = ErrorDomain.Error(trans.PermissionDenied, "BELL_FORBIDDEN", "You may only look. Changes need one of the console's admin roles.")
)

// viewerMethods are the methods of AdminService that change nothing, which
// a viewer may call. Any other method, a new one included, needs an admin.
var viewerMethods = map[string]bool{
	"GetOperator": true, "ListApps": true, "ListChannels": true, "GetOverview": true,
	"SearchNotifications": true, "GetNotification": true,
	"GetApp": true, "ListAppKeys": true, "GetChannel": true, "ListChannelVersions": true,
	"ListBuiltinTemplates": true, "ListTemplates": true, "GetTemplate": true, "PreviewTemplate": true,
	"ListTemplateVersions": true, "GetTemplateVersion": true,
	"GetPreferences": true, "ListAuditEvents": true,
}

// ownMethods are the methods of AdminService about the caller alone, for
// whoever signs in to the console's app. Those who settle reports in lark need
// no role in bell to see that one waits.
var ownMethods = map[string]bool{"ListMyInbox": true, "MarkMyInboxRead": true, "GetMyNotices": true, "SetMyNotices": true}

// Operators authenticates the people who use the console: by ward's access
// tokens of the console's app, and by nothing else.
type Operators struct {
	// Verifier checks access tokens of the console's app. It has no gateway
	// secrets, so that a gateway's signed headers do not make an operator.
	Verifier *ward.Verifier
	// AdminRoles and ViewerRoles are the roles in that app that let someone
	// make changes, and read.
	AdminRoles, ViewerRoles []string
}

// Operator is who is calling.
type Operator struct {
	ID   string
	Name string
	// Admin says that they may make changes and see addresses in full.
	Admin bool
}

type operatorKey struct{}

func operatorOf(ctx context.Context) Operator {
	op, _ := ctx.Value(operatorKey{}).(Operator)
	return op
}

// authorize lets an operator through to a method that their roles allow, and
// names them in the audit log. A machine is no operator.
func (o *Operators) authorize(ctx context.Context, method string) (context.Context, error) {
	id, ok := ward.FromContext(ctx)
	if !ok || id.UserID == "" || id.IsMachine() {
		return ctx, errNotOperator
	}
	op := Operator{ID: id.UserID, Name: id.Username, Admin: id.HasRole(o.AdminRoles...)}
	if op.Name == "" {
		op.Name = id.Email
	}
	switch {
	case op.Admin, ownMethods[strings.TrimPrefix(method, adminPrefix)]:
	case !id.HasRole(o.ViewerRoles...):
		return ctx, errNotOperator
	case !viewerMethods[strings.TrimPrefix(method, adminPrefix)]:
		return ctx, errViewerOnly
	}
	ctx = wake.WithOrigin(ctx, wake.Origin{Actor: wake.UserActor(op.ID), Client: wake.Client{IP: mw.PeerIP(ctx)}})
	return context.WithValue(ctx, operatorKey{}, op), nil
}

// middleware authenticates and authorizes the calls of AdminService. A
// streaming one, of which there is none, is refused.
func (o *Operators) middleware(logger *slog.Logger) []mw.Server {
	roles := mw.Server{Unary: func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		ctx, err := o.authorize(ctx, info.FullMethod)
		if err != nil {
			return nil, err
		}
		return next(ctx, req)
	}}
	// The console shares the process and the database with what sends. It gets
	// few of the connections, and none for long.
	slots := make(chan struct{}, adminCalls)
	load := mw.Server{Unary: func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		ctx, cancel := context.WithTimeout(ctx, adminTimeout)
		defer cancel()
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		case <-ctx.Done():
			return nil, errBusy
		}
		return next(ctx, req)
	}}
	return []mw.Server{mw.Authenticate(o.Verifier.Authenticate), mw.Log(logger, mw.LogConfig{}), roles, load, mw.MapErrors(ToPublic)}
}

// split sends the calls of AdminService through admin, and the others
// through apps.
func split(admin, apps []mw.Server) mw.Server {
	adminUnary, _ := mw.ServerChain(admin...)
	unary, stream := mw.ServerChain(apps...)
	return mw.Server{
		Unary: func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
			chain := unary
			if strings.HasPrefix(info.FullMethod, adminPrefix) {
				chain = adminUnary
			}
			for _, step := range slices.Backward(chain) {
				after := next
				next = func(ctx context.Context, req any) (any, error) { return step(ctx, req, info, after) }
			}
			return next(ctx, req)
		},
		Stream: func(impl any, ss grpc.ServerStream, info *grpc.StreamServerInfo, next grpc.StreamHandler) error {
			if strings.HasPrefix(info.FullMethod, adminPrefix) {
				return errNotOperator
			}
			for _, step := range slices.Backward(stream) {
				after := next
				next = func(impl any, ss grpc.ServerStream) error { return step(impl, ss, info, after) }
			}
			return next(impl, ss)
		},
	}
}
