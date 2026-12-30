// Package ward looks users up in ward, the platform's identity service, over
// its gRPC API with each app's secret key: their verified email addresses
// and phone numbers, their openids for a WeChat Official Account, the push
// tokens of their open sessions, and who manages the credentials of an
// organization.
package ward

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/trans/rpc"
	accessv1 "github.com/luminyra/ward/api/gen/go/ward/access/v1"
	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	wardsdk "github.com/luminyra/ward/sdk/go"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Target is a push token of one of a user's open sessions.
type Target = wardsdk.PushTarget

// Keys returns the secret key at ward of an app, empty for one that has none.
type Keys func(app string) (string, error)

// Client calls ward with the apps' secret keys, each call bounded by a
// timeout. Apps without a secret key are not looked up: their users are
// taken to exist, without addresses or devices.
type Client struct {
	conn    *grpc.ClientConn // nil without an address of ward
	keys    Keys
	timeout time.Duration

	mu   sync.Mutex
	apps map[string]app
}

// app is the client of an app, with the key it was made with.
type app struct {
	key string
	*wardsdk.App
}

var _ notifications.Directory = (*Client)(nil)

// Dial returns a client of the ward at address over a connection with opts, or
// one without ward when address is empty. It connects when first used, and asks
// for an app's key at each call.
func Dial(address string, insecure bool, opts rpc.ClientOptions, keys Keys, timeout time.Duration) (*Client, error) {
	c := &Client{keys: keys, timeout: timeout, apps: map[string]app{}}
	if address == "" {
		return c, nil
	}
	conn, err := rpc.DialTLS(address, insecure, opts)
	if err != nil {
		return nil, err
	}
	c.conn = conn
	return c, nil
}

// app returns the client of an app, nil for one without a secret key.
func (c *Client) app(id string) (*wardsdk.App, error) {
	if c.conn == nil {
		return nil, nil
	}
	key, err := c.keys(id)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", notifications.ErrWardKey, err)
	}
	if key == "" {
		return nil, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if a, ok := c.apps[id]; ok && a.key == key {
		return a.App, nil
	}
	cc := rpc.WithDefaultKey(c.conn, key)
	a := app{key: key, App: &wardsdk.App{ID: id, Users: userv1.NewUserServiceClient(cc), Access: accessv1.NewAccessServiceClient(cc)}}
	c.apps[id] = a
	return a.App, nil
}

func (c *Client) bound(ctx context.Context) (context.Context, context.CancelFunc) {
	if c.timeout > 0 {
		return context.WithTimeout(ctx, c.timeout)
	}
	return ctx, func() {}
}

// answer marks an error of a call as notifications.ErrUnanswered, unless ward
// answered with it, and as notifications.ErrWardKey when it refused the key.
func answer(err error) error {
	switch status.Code(err) {
	case codes.Unavailable, codes.DeadlineExceeded, codes.ResourceExhausted, codes.Internal, codes.Unknown, codes.Aborted, codes.Canceled:
		return fmt.Errorf("%w: %w", notifications.ErrUnanswered, err)
	case codes.Unauthenticated, codes.PermissionDenied:
		return fmt.Errorf("%w: %w", notifications.ErrWardKey, err)
	}
	return err
}

// Contact returns a user's verified addresses.
func (c *Client) Contact(ctx context.Context, app, user string) (notifications.Contact, error) {
	a, err := c.app(app)
	if err != nil {
		return notifications.Contact{}, err
	}
	if a == nil {
		return notifications.Contact{Found: true}, nil
	}
	ctx, cancel := c.bound(ctx)
	defer cancel()
	u, err := a.Users.GetUser(ctx, &userv1.GetUserRequest{UserId: user})
	if status.Code(err) == codes.NotFound {
		return notifications.Contact{}, nil
	}
	if err != nil {
		return notifications.Contact{}, answer(err)
	}
	contact := notifications.Contact{Found: true, Disabled: u.GetDisabled()}
	if u.GetEmailVerified() {
		contact.Email = u.GetEmail()
	}
	if u.GetPhoneVerified() {
		contact.Phone = u.GetPhone()
	}
	return contact, nil
}

// weChatIssuer is the issuer of the identities that ward has of WeChat.
const weChatIssuer = "https://open.weixin.qq.com"

// WeChatOpenID returns the openid of a user for the Official Account whose
// AppID is account: ward has it of users who signed in with that account,
// inside WeChat.
func (c *Client) WeChatOpenID(ctx context.Context, app, user, account string) (string, error) {
	a, err := c.app(app)
	if err != nil || a == nil {
		return "", err
	}
	ctx, cancel := c.bound(ctx)
	defer cancel()
	r, err := a.Users.ListUserIdentities(ctx, &userv1.ListUserIdentitiesRequest{UserId: user})
	if status.Code(err) == codes.NotFound {
		return "", nil
	}
	if err != nil {
		return "", answer(err)
	}
	for _, id := range r.GetIdentities() {
		if openID := id.GetOpenIds()[account]; id.GetIssuer() == weChatIssuer && openID != "" {
			return openID, nil
		}
	}
	return "", nil
}

// The roles that coffer goes by: a member of an organization with the first
// manages its credentials, unless they hold the second in the app.
const (
	roleCredentialAdmin = "credential_admin"
	roleAgent           = "agent"
)

// CredentialAdmins returns the users of app who may decide about the
// credentials of an organization, by coffer's rule: its members with the
// credential_admin role, but for accounts with the app's agent role. It
// returns false for an app without a secret key, for which ward cannot be
// asked. An organization that is gone has none.
func (c *Client) CredentialAdmins(ctx context.Context, app, organization string) ([]string, bool, error) {
	a, err := c.app(app)
	if err != nil {
		return nil, true, err
	}
	if a == nil {
		return nil, false, nil
	}
	var out []string
	for token := ""; ; {
		page, err := c.members(ctx, a, organization, token)
		if status.Code(err) == codes.NotFound {
			return nil, true, nil
		}
		if err != nil {
			return nil, true, answer(err)
		}
		for _, m := range page.GetMembers() {
			if !slices.Contains(m.GetRoles(), roleCredentialAdmin) {
				continue
			}
			agent, err := c.isAgent(ctx, a, m.GetUserId())
			if err != nil {
				return nil, true, answer(err)
			}
			if !agent {
				out = append(out, m.GetUserId())
			}
		}
		if token = page.GetNextPageToken(); token == "" {
			return out, true, nil
		}
	}
}

// ManagesCredentials reports whether user is one of those whom
// CredentialAdmins returns, or true for an app without a secret key, for
// which ward cannot be asked. A disabled user manages none.
func (c *Client) ManagesCredentials(ctx context.Context, app, organization, user string) (bool, error) {
	a, err := c.app(app)
	if err != nil {
		return false, err
	}
	if a == nil {
		return true, nil
	}
	access, err := c.access(ctx, a, user)
	if err != nil {
		return false, err
	}
	return !slices.Contains(access.GetRoles(), roleAgent) && slices.ContainsFunc(access.GetOrganizations(), func(m *accessv1.Membership) bool {
		return m.GetOrganization().GetOrganizationId() == organization && slices.Contains(m.GetRoles(), roleCredentialAdmin)
	}), nil
}

// RoleHolders returns the users of app who hold any of roles in it and may sign
// in, each once. It returns false for an app without a secret key, for which
// ward cannot be asked.
func (c *Client) RoleHolders(ctx context.Context, app string, roles []string) ([]string, bool, error) {
	a, err := c.app(app)
	if err != nil {
		return nil, true, err
	}
	if a == nil {
		return nil, false, nil
	}
	var out []string
	for token := ""; ; {
		page, err := c.holders(ctx, a, roles, token)
		if err != nil {
			return nil, true, answer(err)
		}
		for _, u := range page.GetUsers() {
			out = append(out, u.GetUserId())
		}
		if token = page.GetNextPageToken(); token == "" {
			return out, true, nil
		}
	}
}

func (c *Client) holders(ctx context.Context, a *wardsdk.App, roles []string, token string) (*accessv1.ListUsersWithRolesResponse, error) {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	return a.Access.ListUsersWithRoles(ctx, &accessv1.ListUsersWithRolesRequest{Roles: roles, PageSize: 200, PageToken: token})
}

// HoldsRole reports whether user holds any of roles in app, or true for an app
// without a secret key, for which ward cannot be asked. A disabled user holds
// none.
func (c *Client) HoldsRole(ctx context.Context, app, user string, roles []string) (bool, error) {
	a, err := c.app(app)
	if err != nil {
		return false, err
	}
	if a == nil {
		return true, nil
	}
	access, err := c.access(ctx, a, user)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(access.GetRoles(), func(r string) bool { return slices.Contains(roles, r) }), nil
}

// access returns what user may do, which is nothing when ward does not have
// them or has disabled them: ward keeps the roles of a disabled user, for when
// they are enabled again, and says so to whoever asks.
func (c *Client) access(ctx context.Context, a *wardsdk.App, user string) (*accessv1.Access, error) {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	u, err := a.Users.GetUser(ctx, &userv1.GetUserRequest{UserId: user})
	if status.Code(err) == codes.NotFound || err == nil && u.GetDisabled() {
		return &accessv1.Access{}, nil
	}
	if err != nil {
		return nil, answer(err)
	}
	access, err := a.Access.GetAccess(ctx, &accessv1.GetAccessRequest{UserId: user})
	if status.Code(err) == codes.NotFound {
		return &accessv1.Access{}, nil
	}
	return access, answer(err)
}

func (c *Client) members(ctx context.Context, a *wardsdk.App, organization, token string) (*accessv1.ListMembersResponse, error) {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	return a.Access.ListMembers(ctx, &accessv1.ListMembersRequest{OrganizationId: organization, PageSize: 200, PageToken: token})
}

func (c *Client) isAgent(ctx context.Context, a *wardsdk.App, user string) (bool, error) {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	access, err := a.Access.GetAccess(ctx, &accessv1.GetAccessRequest{UserId: user})
	return slices.Contains(access.GetRoles(), roleAgent), err
}

// PushTargets lists the push tokens of a user's open sessions.
func (c *Client) PushTargets(ctx context.Context, app, user string) ([]Target, error) {
	a, err := c.app(app)
	if err != nil || a == nil {
		return nil, err
	}
	ctx, cancel := c.bound(ctx)
	defer cancel()
	targets, err := a.PushTargets(ctx, user)
	return targets, answer(err)
}

// Unregister tells ward that a push service no longer takes a token. A key that
// only reads may not: the token stays until its session ends, and each push
// finds it dead again.
func (c *Client) Unregister(ctx context.Context, app, provider, token string) error {
	a, err := c.app(app)
	if err != nil || a == nil {
		return err
	}
	if key, err := c.keys(app); err != nil || strings.HasPrefix(key, "rk_") {
		return err
	}
	ctx, cancel := c.bound(ctx)
	defer cancel()
	return a.UnregisterPushToken(ctx, provider, token)
}

// Close closes the connection to ward.
func (c *Client) Close() error {
	if c.conn == nil {
		return nil
	}
	return c.conn.Close()
}
