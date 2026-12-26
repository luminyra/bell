package rpc

import (
	"encoding/base64"
	"strings"
	"time"

	bellv1 "github.com/luminyra/bell/api/gen/go/bell/v1"
	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/domain/notify"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var channels = map[notify.Channel]bellv1.Channel{
	notify.Email: bellv1.Channel_CHANNEL_EMAIL, notify.SMS: bellv1.Channel_CHANNEL_SMS, notify.Push: bellv1.Channel_CHANNEL_PUSH,
	notify.Inbox: bellv1.Channel_CHANNEL_INBOX, notify.Webhook: bellv1.Channel_CHANNEL_WEBHOOK,
	notify.WeCom: bellv1.Channel_CHANNEL_WECOM, notify.DingTalk: bellv1.Channel_CHANNEL_DINGTALK,
	notify.Feishu: bellv1.Channel_CHANNEL_FEISHU, notify.WeChat: bellv1.Channel_CHANNEL_WECHAT,
}

func channelOf(c bellv1.Channel) notify.Channel {
	for k, v := range channels {
		if v == c {
			return k
		}
	}
	return ""
}

var states = map[notify.State]bellv1.NotificationState{
	notify.NotificationAccepted: bellv1.NotificationState_NOTIFICATION_STATE_ACCEPTED,
	notify.NotificationPlanned:  bellv1.NotificationState_NOTIFICATION_STATE_PLANNED,
	notify.NotificationFailed:   bellv1.NotificationState_NOTIFICATION_STATE_FAILED,
}

var deliveryStates = map[notify.DeliveryState]bellv1.DeliveryState{
	notify.Pending: bellv1.DeliveryState_DELIVERY_STATE_PENDING, notify.Sent: bellv1.DeliveryState_DELIVERY_STATE_SENT,
	notify.Delivered: bellv1.DeliveryState_DELIVERY_STATE_DELIVERED, notify.Failed: bellv1.DeliveryState_DELIVERY_STATE_FAILED,
	notify.Skipped: bellv1.DeliveryState_DELIVERY_STATE_SKIPPED, notify.Throttled: bellv1.DeliveryState_DELIVERY_STATE_THROTTLED,
	notify.Expired: bellv1.DeliveryState_DELIVERY_STATE_EXPIRED,
}

func timestamp(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t)
}

func recipientOf(r *bellv1.Recipient) notify.Recipient {
	out := notify.Recipient{UserID: r.GetUserId(), Email: r.GetEmail(), Phone: r.GetPhone()}
	for c, x := range map[notify.Channel]notify.Chat{
		notify.WeCom:    {ID: r.GetWecomUserId(), Group: r.GetWecomGroup()},
		notify.DingTalk: {ID: r.GetDingtalkUserId(), Group: r.GetDingtalkGroup()},
		notify.Feishu:   {ID: r.GetFeishuOpenId(), Group: r.GetFeishuGroup()},
		notify.WeChat:   {ID: r.GetWechatOpenid()},
	} {
		if x == (notify.Chat{}) {
			continue
		}
		if out.Chats == nil {
			out.Chats = map[notify.Channel]notify.Chat{}
		}
		out.Chats[c] = x
	}
	return out
}

func recipient(r notify.Recipient) *bellv1.Recipient {
	wecom, dingtalk, feishu := r.Chats[notify.WeCom], r.Chats[notify.DingTalk], r.Chats[notify.Feishu]
	return &bellv1.Recipient{
		UserId: r.UserID, Email: r.Email, Phone: r.Phone,
		WecomUserId: wecom.ID, DingtalkUserId: dingtalk.ID, FeishuOpenId: feishu.ID, WechatOpenid: r.Chats[notify.WeChat].ID,
		WecomGroup: wecom.Group, DingtalkGroup: dingtalk.Group, FeishuGroup: feishu.Group,
	}
}

func draft(r *bellv1.SendRequest) notifications.Draft {
	d := notifications.Draft{
		Recipient: recipientOf(r.GetRecipient()),
		Template:  r.GetTemplate(), Data: r.GetData(), IdempotencyKey: r.GetIdempotencyKey(), Locale: r.GetLocale(),
	}
	for _, c := range r.GetChannels() {
		ch := channelOf(c)
		if ch == "" {
			ch = "unspecified"
		}
		d.Channels = append(d.Channels, ch)
	}
	if r.GetExpireTime() != nil {
		d.ExpireTime = r.GetExpireTime().AsTime()
	}
	return d
}

func notificationOf(n notify.Notification) *bellv1.Notification {
	out := &bellv1.Notification{
		Id: n.ID, Recipient: recipient(n.Recipient),
		Template: n.Template, TemplateVersion: number(n.TemplateVersion), Category: n.Category, Data: n.Data, Locale: n.Locale, IdempotencyKey: n.IdempotencyKey,
		State: states[n.State], CreateTime: timestamp(n.CreateTime), ExpireTime: timestamp(n.ExpireTime),
	}
	if n.Confidential() {
		out.Data = nil
	}
	if n.State == notify.NotificationAccepted {
		out.Locale = ""
	}
	for _, d := range n.Deliveries {
		address := ""
		if d.Address != "" {
			address = notify.Mask(d.Address)
		}
		out.Deliveries = append(out.Deliveries, &bellv1.Delivery{
			Id: d.ID(), Channel: channels[d.Channel], State: deliveryStates[d.State], Address: address, Reason: d.Reason,
			Error: d.Error, Attempts: int32(min(d.Attempts, 1<<30)), ProviderId: d.ProviderID, FallbackOf: d.FallbackOf, ResendOf: d.ResendOf, //nolint:gosec // Bounded.
			CreateTime: timestamp(d.CreateTime), UpdateTime: timestamp(d.UpdateTime), DeliverTime: timestamp(d.DeliverTime),
		})
	}
	return out
}

func inboxItem(it notify.InboxItem) *bellv1.InboxItem {
	return &bellv1.InboxItem{
		Id: it.ID, NotificationId: it.NotificationID, Template: it.Template, Category: it.Category, Title: it.Title,
		Body: it.Body, Data: it.Data, CreateTime: timestamp(it.CreateTime), ReadTime: timestamp(it.ReadTime),
		ExpireTime: timestamp(it.ExpireTime), CloseTime: timestamp(it.CloseTime), Outcome: string(it.Outcome),
	}
}

func preferences(p notify.Preferences) *bellv1.Preferences {
	out := &bellv1.Preferences{Locale: p.Locale, TimeZone: p.TimeZone}
	if p.Quiet.Start != "" {
		out.QuietHours = &bellv1.QuietHours{Start: p.Quiet.Start, End: p.Quiet.End}
	}
	for _, o := range p.OptOuts {
		out.OptOuts = append(out.OptOuts, &bellv1.OptOut{Category: o.Category, Channel: channels[o.Channel]})
	}
	return out
}

func preferencesOf(p *bellv1.Preferences) notify.Preferences {
	out := notify.Preferences{Locale: p.GetLocale(), TimeZone: p.GetTimeZone(), Quiet: notify.QuietHours{Start: p.GetQuietHours().GetStart(), End: p.GetQuietHours().GetEnd()}}
	for _, o := range p.GetOptOuts() {
		c := notify.Channel("")
		if o.GetChannel() != bellv1.Channel_CHANNEL_UNSPECIFIED {
			if c = channelOf(o.GetChannel()); c == "" {
				c = "unknown"
			}
		}
		out.OptOuts = append(out.OptOuts, notify.OptOut{Category: o.GetCategory(), Channel: c})
	}
	return out
}

// The page token is the last item's creation time and ID.
func pageToken(c notifications.Cursor) string {
	if c.Time.IsZero() {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString([]byte(c.Time.UTC().Format(time.RFC3339Nano) + " " + c.ID))
}

func cursorOf(token string) (notifications.Cursor, error) {
	if token == "" {
		return notifications.Cursor{}, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(token)
	stamp, id, ok := strings.Cut(string(b), " ")
	t, terr := time.Parse(time.RFC3339Nano, stamp)
	if err != nil || !ok || terr != nil || id == "" {
		return notifications.Cursor{}, notify.Invalid("page_token", "The page token is invalid.")
	}
	return notifications.Cursor{Time: t, ID: id}, nil
}
