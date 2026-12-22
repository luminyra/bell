package bell

import (
	"context"
	"crypto/tls"
	"errors"
	"strings"
	"time"

	bellv1 "github.com/luminyra/bell/api/gen/go/bell/v1"
	"github.com/luminyra/trans/rpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// The metadata bell reads from a backend's calls.
const (
	authorizationKey = "authorization"
	// userKey names the user a backend acts for, as bell's Bell-User-Id
	// header.
	userKey = "bell-user-id"
)

// ClientConfig says how a backend reaches bell.
type ClientConfig struct {
	// Address is bell's gRPC address: host:port, or disc:///bell with a discoverer.
	Address string `toml:"address" json:"address" env:"ADDRESS" required:"true" usage:"bell's gRPC address, host:port or disc:///bell"`
	// Key is one of the app's bk_ keys in bell's configuration.
	Key string `toml:"key" json:"key" env:"KEY" secret:"true" required:"true" usage:"the app's bk_ key"`
	// Insecure connects without TLS, inside a private network only: the key
	// is sent in the clear.
	Insecure bool `toml:"insecure" json:"insecure" env:"INSECURE" usage:"connect without TLS, inside a private network only"`
}

// Client calls bell as the backend of one app. It is safe for concurrent
// use.
type Client struct {
	conn *grpc.ClientConn
	// Notifications sends notifications and looks them up.
	Notifications bellv1.NotificationServiceClient
	// Inbox reads and changes users' inboxes and preferences: call it with
	// a context from ForUser.
	Inbox bellv1.InboxServiceClient
	// Templates edits, previews and publishes the app's templates in bell's
	// database. It needs one of the app's admin keys as Key.
	Templates bellv1.TemplateServiceClient
}

// Dial returns a client of the bell that cfg names. It connects when first
// used. opts add to the connection, such as interceptors. Statuses come back
// as bell returned them.
func Dial(cfg ClientConfig, opts ...grpc.DialOption) (*Client, error) {
	return Connect(cfg, rpc.ClientOptions{DialOptions: opts, TrustStatus: true})
}

// Connect returns a client of the bell that cfg names over a connection that
// github.com/luminyra/trans/rpc dials with opts. It connects when first
// used. cfg.Address may be disc:///bell when opts.Discoverer can resolve it,
// and opts carry the interceptors and stats handlers of the calls, such as
// those that github.com/luminyra/obs/oteltrans.Client returns. The calls
// use TLS, from opts.TLS when it is set, unless cfg.Insecure.
func Connect(cfg ClientConfig, opts rpc.ClientOptions) (*Client, error) {
	if cfg.Address == "" {
		return nil, errors.New("bell: Address is required")
	}
	if !strings.HasPrefix(cfg.Key, "bk_") {
		return nil, errors.New("bell: Key must be one of the app's keys, starting with bk_")
	}
	if cfg.Insecure {
		opts.TLS = nil
	} else if opts.TLS == nil {
		opts.TLS = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	conn, err := rpc.Dial(cfg.Address, opts)
	if err != nil {
		return nil, err
	}
	cc := keyed{conn, "Bearer " + cfg.Key}
	return &Client{conn: conn, Notifications: bellv1.NewNotificationServiceClient(cc), Inbox: bellv1.NewInboxServiceClient(cc), Templates: bellv1.NewTemplateServiceClient(cc)}, nil
}

// Close closes the connection.
func (c *Client) Close() error { return c.conn.Close() }

// keyed sends the app's key with every call, in place of an authorization the
// context already carries, such as a user's token: bell refuses a call with
// more than one, and with a user's would act for that user, whomever the call
// names.
type keyed struct {
	cc            *grpc.ClientConn
	authorization string
}

func (k keyed) authorize(ctx context.Context) context.Context {
	md, _ := metadata.FromOutgoingContext(ctx)
	md = md.Copy()
	md.Set(authorizationKey, k.authorization)
	return metadata.NewOutgoingContext(ctx, md)
}

func (k keyed) Invoke(ctx context.Context, method string, args, reply any, opts ...grpc.CallOption) error {
	return k.cc.Invoke(k.authorize(ctx), method, args, reply, opts...)
}

func (k keyed) NewStream(ctx context.Context, desc *grpc.StreamDesc, method string, opts ...grpc.CallOption) (grpc.ClientStream, error) {
	return k.cc.NewStream(k.authorize(ctx), desc, method, opts...)
}

// ForUser makes the calls of the context act for the user userID of the
// app: their inbox and preferences.
func ForUser(ctx context.Context, userID string) context.Context {
	md, _ := metadata.FromOutgoingContext(ctx)
	md = md.Copy()
	md.Set(userKey, userID)
	return metadata.NewOutgoingContext(ctx, md)
}

// Channel is a way a notification reaches someone.
type Channel = bellv1.Channel

// The channels.
const (
	ChannelEmail    = bellv1.Channel_CHANNEL_EMAIL
	ChannelSMS      = bellv1.Channel_CHANNEL_SMS
	ChannelPush     = bellv1.Channel_CHANNEL_PUSH
	ChannelInbox    = bellv1.Channel_CHANNEL_INBOX
	ChannelWebhook  = bellv1.Channel_CHANNEL_WEBHOOK
	ChannelWeCom    = bellv1.Channel_CHANNEL_WECOM
	ChannelDingTalk = bellv1.Channel_CHANNEL_DINGTALK
	ChannelFeishu   = bellv1.Channel_CHANNEL_FEISHU
	ChannelWeChat   = bellv1.Channel_CHANNEL_WECHAT
)

// Message is a notification to send.
type Message struct {
	// UserID, a ward user, is whom it is for, or a bare address, which
	// reaches only its own channel.
	UserID string
	Email  string
	Phone  string
	// WeComUserID, DingTalkUserID and FeishuOpenID name a person of the
	// company in WeCom, DingTalk and Feishu or Lark. ward does not know
	// them. WeChatOpenID is a follower's openid for the app's Official
	// Account, for one that ward does not have.
	WeComUserID    string
	DingTalkUserID string
	FeishuOpenID   string
	WeChatOpenID   string
	// WeComGroup, DingTalkGroup and FeishuGroup name a group robot of the
	// app in bell's configuration, for a message to its group in place of
	// one to a person.
	WeComGroup    string
	DingTalkGroup string
	FeishuGroup   string
	// Template names a template in bell's configuration, or one of the app's
	// in bell's database, and Data holds the
	// values of its placeholders.
	Template string
	Data     map[string]string
	// Channels, when not empty, are used in place of the template's.
	Channels []Channel
	// IdempotencyKey names the notification within the app: sending the same
	// key again returns the first notification and sends nothing. Use it
	// whenever a send may be retried, such as from an event handler.
	IdempotencyKey string
	// Locale words it in another language than the user's.
	Locale string
	// ExpireTime, when not zero, is when nothing more of it is sent.
	ExpireTime time.Time
}

// Send asks bell to send m and returns the notification bell accepted, and
// whether the idempotency key named an earlier one. Delivery happens in the
// background: look it up with Notification, or hear of it with Events.
func (c *Client) Send(ctx context.Context, m Message) (*bellv1.Notification, bool, error) {
	req := &bellv1.SendRequest{
		Recipient: &bellv1.Recipient{
			UserId: m.UserID, Email: m.Email, Phone: m.Phone,
			WecomUserId: m.WeComUserID, DingtalkUserId: m.DingTalkUserID, FeishuOpenId: m.FeishuOpenID, WechatOpenid: m.WeChatOpenID,
			WecomGroup: m.WeComGroup, DingtalkGroup: m.DingTalkGroup, FeishuGroup: m.FeishuGroup,
		},
		Template: m.Template, Data: m.Data, Channels: m.Channels, IdempotencyKey: m.IdempotencyKey, Locale: m.Locale,
	}
	if !m.ExpireTime.IsZero() {
		req.ExpireTime = timestamppb.New(m.ExpireTime)
	}
	resp, err := c.Notifications.Send(ctx, req)
	if err != nil {
		return nil, false, err
	}
	return resp.GetNotification(), resp.GetDuplicate(), nil
}

// Notification returns a notification of the app, with what became of it
// on each channel.
func (c *Client) Notification(ctx context.Context, id string) (*bellv1.Notification, error) {
	return c.Notifications.GetNotification(ctx, &bellv1.GetNotificationRequest{Id: id})
}

// ListInbox lists a page of the user's inbox, newest first.
func (c *Client) ListInbox(ctx context.Context, userID string, req *bellv1.ListInboxRequest) (*bellv1.ListInboxResponse, error) {
	if req == nil {
		req = &bellv1.ListInboxRequest{}
	}
	return c.Inbox.ListInbox(ForUser(ctx, userID), req)
}

// UnreadCount counts the user's unread inbox items.
func (c *Client) UnreadCount(ctx context.Context, userID string) (int64, error) {
	resp, err := c.Inbox.GetUnreadCount(ForUser(ctx, userID), &bellv1.GetUnreadCountRequest{})
	return resp.GetUnreadCount(), err
}

// MarkRead marks items of the user's inbox read and returns the unread
// count.
func (c *Client) MarkRead(ctx context.Context, userID string, ids ...string) (int64, error) {
	resp, err := c.Inbox.MarkRead(ForUser(ctx, userID), &bellv1.MarkReadRequest{Ids: ids})
	return resp.GetUnreadCount(), err
}

// MarkAllRead marks the user's items created up to before, or all of them
// when before is zero, read, and returns the unread count.
func (c *Client) MarkAllRead(ctx context.Context, userID string, before time.Time) (int64, error) {
	req := &bellv1.MarkAllReadRequest{}
	if !before.IsZero() {
		req.Before = timestamppb.New(before)
	}
	resp, err := c.Inbox.MarkAllRead(ForUser(ctx, userID), req)
	return resp.GetUnreadCount(), err
}

// Preferences returns the user's preferences.
func (c *Client) Preferences(ctx context.Context, userID string) (*bellv1.Preferences, error) {
	return c.Inbox.GetPreferences(ForUser(ctx, userID), &bellv1.GetPreferencesRequest{})
}

// SetPreferences replaces the user's preferences and returns them as bell
// stored them.
func (c *Client) SetPreferences(ctx context.Context, userID string, p *bellv1.Preferences) (*bellv1.Preferences, error) {
	return c.Inbox.UpdatePreferences(ForUser(ctx, userID), &bellv1.UpdatePreferencesRequest{Preferences: p})
}
