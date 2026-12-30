// Package event is what bell tells other services: the events it publishes
// to NATS JetStream and posts to an app's webhook endpoint, of inbox items,
// read marks and finished deliveries, and the body of the webhooks of its
// webhook channel.
//
// It is a module of its own that imports the standard library and dove's
// event envelope alone, so that any service can decode bell's events without
// bell's gRPC contract. The Events of github.com/luminyra/bell/sdk/go give each event to
// a function of its type; Decode and TypeOf decode a body by hand.
package event

import (
	"cmp"
	"time"

	"github.com/luminyra/dove/envelope"
)

// Type says what an event tells of. bell may add types, which a receiver
// acknowledges and ignores. Its Matches and MatchesAny compare it with
// patterns such as "inbox.*".
type Type = envelope.Type

// The types of event.
const (
	// InboxCreated tells of an item put in a user's inbox. Its data is
	// InboxItemData.
	InboxCreated Type = "inbox.created"
	// InboxUpdated tells of an item in a user's inbox whose matter was
	// settled, so that bell closed and reworded it. Its data is
	// InboxItemData, as the item now is.
	InboxUpdated Type = "inbox.updated"
	// InboxRead tells of items of a user's inbox marked read. Its data is
	// InboxReadData.
	InboxRead Type = "inbox.read"
	// DeliveryFinished tells of a delivery that ended: sent, delivered,
	// failed, skipped, throttled or expired. Its data is DeliveryData.
	DeliveryFinished Type = "delivery.finished"
	// Notification is the body of a webhook of the webhook channel: a
	// notification for the app's endpoint to act on. Its data is
	// NotificationData. It is never published to NATS.
	Notification Type = "notification"
)

// Types lists every type bell sends.
var Types = []Type{InboxCreated, InboxUpdated, InboxRead, DeliveryFinished, Notification}

// DefaultSubjectPrefix comes before the app and the type in the NATS subject
// of an event, when bell's events.subject_prefix is not set.
const DefaultSubjectPrefix = "bell.events"

// Subject returns the NATS subject that bell publishes the events of type t
// of app on: prefix, the app and the type, joined by dots, such as
// bell.events.<app>.inbox.created. An empty prefix means
// DefaultSubjectPrefix.
func Subject(prefix, app string, t Type) string {
	return envelope.Subject(cmp.Or(prefix, DefaultSubjectPrefix), app, t)
}

// Subjects returns the NATS subject filter of every event of app under
// prefix: bell.events.<app>.> by default. An empty app takes every app's.
func Subjects(prefix, app string) string {
	return envelope.Subjects(cmp.Or(prefix, DefaultSubjectPrefix), app)
}

// The headers of an event published to NATS, besides dove's envelope:
// Dove-Id, the event's ID, and Dove-Key, which names the user and orders
// their events.
const (
	// HeaderType holds the event's Type.
	HeaderType = "Bell-Event-Type"
	// HeaderApp holds the ID of the app.
	HeaderApp = "Bell-App-Id"
	// HeaderUser holds the ID of the user whose inbox it is.
	HeaderUser = "Bell-User-Id"
)

// Message is the body of an event, whose Data is that of its Type. ID is the
// Dove-Id header of a NATS message, or the webhook-id header of a webhook.
type Message[D any] = envelope.Message[D]

// InboxItemData is an item put in a user's inbox, or closed in it.
type InboxItemData struct {
	AppID          string            `json:"appId"`
	UserID         string            `json:"userId"`
	ItemID         string            `json:"itemId"`
	NotificationID string            `json:"notificationId"`
	Template       string            `json:"template"`
	Category       string            `json:"category"`
	Title          string            `json:"title"`
	Body           string            `json:"body"`
	Data           map[string]string `json:"data,omitempty"`
	CreateTime     time.Time         `json:"createTime"`
	// ExpireTime is until when the item asks for something, such as a
	// decision; zero for one that asks for nothing.
	ExpireTime time.Time `json:"expireTime,omitzero"`
	// CloseTime is when what it asked for was settled, and Outcome what came
	// of it: approved, denied, expired, canceled, superseded, by a newer item,
	// or withdrawn, from a user who may no longer decide. Both are empty while
	// the item is open.
	CloseTime time.Time `json:"closeTime,omitzero"`
	Outcome   string    `json:"outcome,omitempty"`
	// ReadTime is when the user read it; zero while unread.
	ReadTime time.Time `json:"readTime,omitzero"`
	// UnreadCount is the user's unread count with the item.
	UnreadCount int64 `json:"unreadCount"`
}

// InboxReadData is items of a user's inbox marked read.
type InboxReadData struct {
	AppID  string `json:"appId"`
	UserID string `json:"userId"`
	// ItemIDs are the items marked read; empty when all were.
	ItemIDs []string `json:"itemIds,omitempty"`
	// All is set when every item up to Before was marked read.
	All bool `json:"all,omitempty"`
	// Before is the time up to which all were, when All is set and a time
	// was given.
	Before time.Time `json:"before,omitzero"`
	// UnreadCount is the user's unread count after the change.
	UnreadCount int64 `json:"unreadCount"`
}

// DeliveryData is what became of a notification on one channel. A webhook
// that its endpoint accepts later is told of once more, as delivered.
type DeliveryData struct {
	AppID          string `json:"appId"`
	NotificationID string `json:"notificationId"`
	DeliveryID     string `json:"deliveryId"`
	// UserID is the recipient's, when the notification named a user.
	UserID   string `json:"userId,omitempty"`
	Template string `json:"template"`
	Category string `json:"category"`
	// Channel is email, sms, push, inbox, webhook, wecom, dingtalk, feishu
	// or wechat.
	Channel string `json:"channel"`
	// State is sent, delivered, failed, skipped, throttled or expired.
	State string `json:"state"`
	// Reason says why it failed or was skipped: opted_out, no_address,
	// no_devices, not_configured, unknown_user, country_not_allowed,
	// not_allowed, refused, error, rate_limited or expired.
	Reason string `json:"reason,omitempty"`
	// FallbackOf is the delivery this one stands in for.
	FallbackOf string `json:"fallbackOf,omitempty"`
	// Attempts is how many times it was tried.
	Attempts   int       `json:"attempts"`
	FinishTime time.Time `json:"finishTime"`
}

// NotificationData is a notification sent to the app's webhook endpoint,
// worded in the recipient's language.
type NotificationData struct {
	AppID          string `json:"appId"`
	NotificationID string `json:"notificationId"`
	// The recipient, as the Send call named them.
	UserID         string            `json:"userId,omitempty"`
	Email          string            `json:"email,omitempty"`
	Phone          string            `json:"phone,omitempty"`
	WeComUserID    string            `json:"wecomUserId,omitempty"`
	DingTalkUserID string            `json:"dingtalkUserId,omitempty"`
	FeishuOpenID   string            `json:"feishuOpenId,omitempty"`
	WeChatOpenID   string            `json:"wechatOpenid,omitempty"`
	WeComGroup     string            `json:"wecomGroup,omitempty"`
	DingTalkGroup  string            `json:"dingtalkGroup,omitempty"`
	FeishuGroup    string            `json:"feishuGroup,omitempty"`
	Template       string            `json:"template"`
	Category       string            `json:"category"`
	Locale         string            `json:"locale"`
	Title          string            `json:"title"`
	Body           string            `json:"body"`
	Data           map[string]string `json:"data,omitempty"`
	// CreateTime is when the notification was accepted.
	CreateTime time.Time `json:"createTime"`
}

// ErrMalformed marks a body that is not an event, which no retry can handle:
// a consumer should drop it.
var ErrMalformed = envelope.ErrMalformed

// TypeOf returns the type of the event in body.
func TypeOf(body []byte) (Type, error) { return envelope.TypeOf(body) }

// Decode decodes body, the event whose ID is id, as a Message of D, the data
// of its type.
func Decode[D any](id string, body []byte) (Message[D], error) {
	return envelope.Decode[D](id, body)
}
