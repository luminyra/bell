// Package ward looks users up in ward, the platform's identity service, over
// its gRPC API with each app's secret key: their verified email addresses
// and phone numbers, their openids for a WeChat Official Account, and the
// push tokens of their open sessions.
package ward

import (
	"context"
	"time"

	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/trans/rpc"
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
		return notifications.Contact{}, err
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
		return "", err
	}
	for _, id := range r.GetIdentities() {
		if openID := id.GetOpenIds()[account]; id.GetIssuer() == weChatIssuer && openID != "" {
			return openID, nil
		}
	}
	return "", nil
}

// PushTargets lists the push tokens of a user's open sessions.
func (c *Client) PushTargets(ctx context.Context, app, user string) ([]Target, error) {
	if c.api == nil || !c.keyed[app] {
		return nil, nil
	}
	ctx, cancel := c.bound(ctx)
	defer cancel()
	return c.api.PushTargets(ctx, app, user)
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
