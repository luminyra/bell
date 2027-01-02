package rpc

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/luminyra/dock/httptools"
	"github.com/luminyra/resil"
	"github.com/luminyra/trans"
	"github.com/luminyra/trans/rpc/mw"
	"github.com/luminyra/wake"
	ward "github.com/luminyra/ward/sdk/go"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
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
	id, ok := ward.UserFromContext(ctx)
	if !ok {
		return ctx, errNotOperator
	}
	op := Operator{ID: id.UserID, Name: id.DisplayName(), Admin: id.HasRole(o.AdminRoles...)}
	switch {
	case op.Admin, ownMethods[strings.TrimPrefix(method, adminPrefix)]:
	case !id.HasRole(o.ViewerRoles...):
		return ctx, errNotOperator
	case !viewerMethods[strings.TrimPrefix(method, adminPrefix)]:
		return ctx, errViewerOnly
	}
	ctx = wake.WithOrigin(ctx, wake.Origin{Actor: wake.UserActor(op.ID), Client: wake.Client{IP: mw.PeerIP(ctx), UserAgent: mcpClient(ctx)}})
	return context.WithValue(ctx, operatorKey{}, op), nil
}

// mcpClient is what the audit log has of the client of a call that came over
// MCP: "mcp" and the client's name for itself. It is empty for any other call.
func mcpClient(ctx context.Context) string {
	md, _ := metadata.FromIncomingContext(ctx)
	if !slices.Contains(md.Get(httptools.HeaderVia), "mcp") {
		return ""
	}
	return strings.TrimSpace("mcp " + strings.Join(md.Get(httptools.HeaderClient), " "))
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
	deadline, load := adminCapacity()
	return []mw.Server{
		mw.Authenticate(o.Verifier.Authenticate),
		mw.Log(logger, mw.LogConfig{}),
		roles,
		deadline, load,
		mw.MapErrors(ToPublic),
	}
}

// The console shares the process and the database with what sends. It gets
// few of the connections, and none for long.
func adminCapacity() (deadline, load mw.Server) {
	limit, err := resil.NewBulkhead(resil.BulkheadConfig{MaxConcurrent: adminCalls, MaxWait: adminTimeout})
	if err != nil {
		panic(err)
	}
	return mw.Deadline(mw.DeadlineConfig{Default: adminTimeout, Max: adminTimeout}), mw.BulkheadWithRejection(limit, errBusy)
}
