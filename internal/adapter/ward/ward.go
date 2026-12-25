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
	"time"

	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/trans/rpc"
	accessv1 "github.com/luminyra/ward/api/gen/go/ward/access/v1"
	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	wardsdk "github.com/luminyra/ward/sdk"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Target is a push token of one of a user's open sessions.
type Target = wardsdk.PushTarget

// API is the part of ward's API that bell calls, as *wardsdk.Client
// provides it.
type API interface {
	App(appID string) (*wardsdk.App, error)
	PushTargets(ctx context.Context, appID, userID string) ([]Target, error)
	UnregisterPushToken(ctx context.Context, appID, provider, token string) error
}

// Client calls ward with the apps' secret keys, each call bounded by a
// timeout. Apps without a secret key are not looked up: their users are
// taken to exist, without addresses or devices.
type Client struct {
	api     API // nil without secret keys
	keyed   map[string]bool
	timeout time.Duration
}

var _ notifications.Directory = (*Client)(nil)

// Dial returns a client of the ward that cfg names over a connection with
// opts, or one without ward when cfg has no secret key. It connects when
// first used.
func Dial(cfg wardsdk.ClientConfig, opts rpc.ClientOptions, timeout time.Duration) (*Client, error) {
	if len(cfg.SecretKeys) == 0 {
		return &Client{timeout: timeout}, nil
	}
	api, err := wardsdk.Connect(cfg, opts)
	if err != nil {
		return nil, err
	}
	return New(api, cfg.SecretKeys, timeout), nil
}

// New returns a client of api, for the apps of keys.
func New(api API, keys map[string]string, timeout time.Duration) *Client {
	c := &Client{api: api, keyed: map[string]bool{}, timeout: timeout}
	for app := range keys {
		c.keyed[app] = true
	}
	return c
}

func (c *Client) bound(ctx context.Context) (context.Context, context.CancelFunc) {
	if c.timeout > 0 {
		return context.WithTimeout(ctx, c.timeout)
	}
	return ctx, func() {}
}

// answer marks an error of a call as notifications.ErrUnanswered, unless ward
// answered with it.
func answer(err error) error {
	switch status.Code(err) {
	case codes.Unavailable, codes.DeadlineExceeded, codes.ResourceExhausted, codes.Internal, codes.Unknown, codes.Aborted, codes.Canceled:
		return fmt.Errorf("%w: %w", notifications.ErrUnanswered, err)
	}
	return err
}

// Contact returns a user's verified addresses.
func (c *Client) Contact(ctx context.Context, app, user string) (notifications.Contact, error) {
	if c.api == nil || !c.keyed[app] {
		return notifications.Contact{Found: true}, nil
	}
	a, err := c.api.App(app)
	if err != nil {
		return notifications.Contact{}, err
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
	if c.api == nil || !c.keyed[app] {
		return "", nil
	}
	a, err := c.api.App(app)
	if err != nil {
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
	if c.api == nil || !c.keyed[app] {
		return nil, false, nil
	}
	a, err := c.api.App(app)
	if err != nil {
		return nil, true, err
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
// which ward cannot be asked.
func (c *Client) ManagesCredentials(ctx context.Context, app, organization, user string) (bool, error) {
	if c.api == nil || !c.keyed[app] {
		return true, nil
	}
	a, err := c.api.App(app)
	if err != nil {
		return false, err
	}
	ctx, cancel := c.bound(ctx)
	defer cancel()
	access, err := a.Access.GetAccess(ctx, &accessv1.GetAccessRequest{UserId: user})
	if status.Code(err) == codes.NotFound {
		return false, nil
	}
	if err != nil {
		return false, answer(err)
	}
	return !slices.Contains(access.GetRoles(), roleAgent) && slices.ContainsFunc(access.GetOrganizations(), func(m *accessv1.Membership) bool {
		return m.GetOrganization().GetOrganizationId() == organization && slices.Contains(m.GetRoles(), roleCredentialAdmin)
	}), nil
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
	if c.api == nil || !c.keyed[app] {
		return nil, nil
	}
	ctx, cancel := c.bound(ctx)
	defer cancel()
	targets, err := c.api.PushTargets(ctx, app, user)
	return targets, answer(err)
}

// Unregister tells ward that a push service no longer takes a token.
func (c *Client) Unregister(ctx context.Context, app, provider, token string) error {
	if c.api == nil || !c.keyed[app] {
		return nil
	}
	ctx, cancel := c.bound(ctx)
	defer cancel()
	return c.api.UnregisterPushToken(ctx, app, provider, token)
}

// Close closes the connection to ward.
func (c *Client) Close() error {
	if closer, ok := c.api.(interface{ Close() error }); ok {
		return closer.Close()
	}
	return nil
}
