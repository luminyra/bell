// Package mcp serves the API of bell's console as the tools of an MCP server,
// for an AI that an operator signed in. A tool is a method of
// bell.admin.v1.AdminService: a call goes through the HTTP gateway with the
// operator's own token, as one of the console does.
package mcp

import (
	_ "embed"
	"log/slog"
	"net/http"

	adminv1 "github.com/luminyra/bell/api/gen/go/bell/admin/v1"
	"github.com/luminyra/dock"
	"github.com/luminyra/dock/httptools"
	"github.com/luminyra/dock/prototools"
)

// Path is where the console's MCP endpoint is.
const Path = "/console/mcp"

// comments has the comments of bell's .proto files. scripts/generate.sh
// writes it.
//
//go:embed comments.binpb
var comments []byte

const instructions = `bell sends an app's notifications by email, SMS, push, chat, webhooks and an inbox. ` +
	`Every app has its own channels, templates and limits; list_apps has the app IDs. ` +
	`Reading needs a viewer or admin role of bell's console, and changes an admin role; the caller's own inbox needs none. ` +
	`Changes take effect at once and are recorded in the audit log under the operator.`

// channelSettings are the names of the settings of each channel, which the
// README explains. The .proto file has them as a map.
const channelSettings = ` The names, with * for those that are secrets and go in secrets:
email: addr (host:port), security (starttls, tls or none), from, username, password*, timeout, local_name.
sms, one provider: aliyun.access_key_id, aliyun.access_key_secret*, aliyun.sign_name, aliyun.region_id, aliyun.endpoint; or tencent.secret_id, tencent.secret_key*, tencent.sdk_app_id, tencent.sign_name, tencent.region, tencent.endpoint; or twilio.account_sid, twilio.username, twilio.password*, twilio.from, twilio.messaging_service_sid, twilio.status_callback, twilio.auth_token*, twilio.endpoint; and countries, such as "+86, +65".
push: apns.team_id, apns.key_id, apns.key*, apns.topic, apns.push_type, apns.token_refresh, apns.development, apns.endpoint, and the same under apns_sandbox; fcm.credentials*, fcm.project_id, fcm.channel, fcm.validate_only, fcm.endpoint; wns.tenant_id, wns.client_id, wns.client_secret*, wns.token_url, wns.scope; ttl.
webhook: url*, secret*, previous_secret*, events.
wecom: corp_id, agent_id, secret*, endpoint, groups.<name>.url*.
dingtalk: client_id, client_secret*, robot_code, endpoint, groups.<name>.url*, groups.<name>.secret*.
feishu: app_id, app_secret*, endpoint, accounts_endpoint, groups.<name>.url*, groups.<name>.secret*.
wechat: app_id, app_secret*, endpoint.
inbox has none.`

// service says of each method what its .proto file does not.
func service() prototools.Service {
	read, write, destroy := httptools.Read(), httptools.Write(), httptools.Destroy()
	const (
		channelRevision  = "The revision that get_channel returned, or 0 for a channel that is not set up. When somebody changed the channel since, it fails with BELL_SETTINGS_CHANGED: read it again."
		templateRevision = "The template's revision, from get_template. When somebody changed the draft since, it fails with BELL_TEMPLATE_CHANGED: read it again."
		requestID        = "Names this test: a new random ID for each, at most 64 letters, digits and hyphens. A repeated one sends nothing and returns the first outcome."
	)
	return prototools.Service{
		Descriptor: adminv1.File_bell_admin_v1_admin_proto.Services().ByName("AdminService"),
		Comments:   comments,
		Methods: map[string]prototools.Method{
			"ListMyInbox": {Description: "Lists what waits for the caller and what they were told of, such as reports to settle in lark or murmur, newest first. It is the operator's own list alone, and needs no role in bell."},
			"MarkMyInboxRead": {
				Annotations: write, Required: []string{"ids"},
				Description: "Marks some of the caller's own inbox items read. It settles nothing of what they are about.",
				Fields:      map[string]string{"ids": "IDs of items, from list_my_inbox."},
			},
			"SetMyNotices": {
				Annotations: write, Required: []string{"email", "push"},
				Description: "Chooses by which ways besides the inbox the caller alone is told of what waits for them, as get_my_notices returns them. The inbox has everything whatever it says.",
				Fields:      map[string]string{"email": "Whether to be told by mail too.", "push": "Whether to be told by push notification too."},
			},

			"GetApp": {Description: "Returns an app with its settings: language, categories, limits, whether it is on, and the revision that update_app takes."},
			"CreateApp": {
				Annotations: write, Required: []string{"appId"},
				Description: "Adds an app of ward to those that bell serves, with nothing but its inbox set up. Then set its ward key, without which users get no mail, texts or push notifications, and its channels.",
			},
			"UpdateApp": {
				Annotations: write, Required: []string{"revision", "enabled", "defaultLocale", "categories", "limits"},
				Description: "Replaces all settings of an app at once. Read them with get_app, change what should change and give all of them back: a category or limit that is left out is removed. With enabled false the app sends nothing, its keys and its users' tokens are refused, and what waits to be sent is skipped.",
				Fields: map[string]string{
					"revision":   "The revision that get_app returned. When somebody changed the app since, it fails with BELL_SETTINGS_CHANGED: read it again.",
					"categories": "All of the app's own categories, those that stay among them. One of a live template cannot go.",
					"limits":     "All of the app's limits, those that stay among them.",
				},
			},
			"SetWardKey": {
				Annotations: write, Required: []string{"key"},
				Description: "Sets the secret key with which bell asks ward about the app's users, or removes it. ward is asked first whether the key is the app's. Without a key users get no mail, texts or push notifications unless the sender names an address.",
				Fields:      map[string]string{"key": "One of the app's secret keys at ward, which start with sk_ or rk_. The console's own app takes only one that reads, rk_. Empty removes the key that bell has."},
			},
			"DeleteApp": {
				Annotations: destroy,
				Description: "Deletes an app from bell with its keys, channels and templates, for good. Only one that has never been used can be deleted; turn any other off with update_app. The app at ward stays.",
			},

			"CreateAppKey": {
				Annotations: write, Required: []string{"name"},
				Description: "Makes a key with which the app's backends send notifications. The answer has the key itself in secret, this once: nobody can read it again.",
				Fields:      map[string]string{"admin": "Whether the key may also edit the app's templates."},
			},
			"RevokeAppKey": {
				Annotations: destroy,
				Description: "Deletes a key for good. Backends that use it are refused within about a second.",
				Fields:      map[string]string{"keyId": "The key's ID, from list_app_keys."},
			},

			"GetChannel": {Description: "Returns the settings of a channel that an app has set up, with the revision that save_channel takes. Of its secrets it tells only which there are, and how they end."},
			"SaveChannel": {
				Annotations: write, Required: []string{"revision", "enabled", "settings", "keepSecrets"},
				Description: "Sets up a channel, or replaces all its settings with a new version, which is in use within about a second. Read them with get_channel, change what should change and give all of them back: a setting that is left out is unset, and a secret that is neither in secrets nor in keepSecrets is dropped. The settings are checked first. Addresses in internal networks are refused. test_channel sends a message through the result, and rollback_channel goes back.",
				Fields: map[string]string{
					"revision":    channelRevision,
					"enabled":     "Whether the app sends on the channel. What waits for a channel that is off is skipped.",
					"settings":    "All settings that are no secret, by name; those left out are not set." + channelSettings,
					"secrets":     "The secrets that are new, by name.",
					"keepSecrets": "The names of the secrets that stay as they are, from secretHints of get_channel; any other is dropped. One cannot stay when the server that it is sent to changes.",
				},
			},
			"EnableChannel": {
				Annotations: write,
				Description: "Turns on a channel that is set up and was turned off. The app sends on it again at once.",
			},
			"DisableChannel": {
				Annotations: write,
				Description: "Turns a channel off. Its settings stay, for enable_channel. What waits to be sent on it is skipped, and is not sent later.",
			},
			"RollbackChannel": {
				Annotations: write, Required: []string{"version"},
				Description: "Makes an earlier version of a channel's settings live again at once, with the secrets that it had.",
				Fields:      map[string]string{"version": "The version, from list_channel_versions."},
			},
			"DeleteChannel": {
				Annotations: destroy,
				Description: "Deletes a channel with its secrets and every version of its settings, for good. The app no longer sends on it. To stop it for a while, use disable_channel.",
			},
			"TestChannel": {
				Annotations: write, Required: []string{"requestId"},
				Description: "Sends one real message through the live settings of a channel to an address, also while the channel is turned off, and answers with what the provider said.",
				Fields: map[string]string{
					"requestId": requestID,
					"params":    "The values of the parameters of template.",
				},
			},

			"GetOverview":         {Description: "Counts the deliveries of the last hours by channel and state, for one app or all, with what failed most."},
			"SearchNotifications": {Annotations: read, Description: "Lists notifications that fit every filter given, the newest first, without their data. get_notification has the deliveries, attempts and errors of one."},
			"GetNotification":     {Description: "Returns a notification with its data, its deliveries, their attempts and errors, and the deliveries that resend_delivery takes."},
			"ResendDelivery": {
				Annotations: write,
				Description: "Sends a failed or throttled delivery again: it plans a new one on the same channel, as the user and their preferences are now. A delivery is sent again once: calling again returns the same new delivery, which can be sent again in turn if it fails.",
				Fields:      map[string]string{"id": "The delivery's ID, one of resendable of get_notification."},
			},

			"ListTemplates": {Description: "Lists the templates that an app has of its own, by name, without their texts. list_builtin_templates has those that come with bell, which serve every app without a live one of the same name."},
			"GetTemplate":   {Description: "Returns a template of an app with its draft, its texts and the revision that update_template and publish_template take."},
			"CreateTemplate": {
				Annotations: write, Required: []string{"name", "content"},
				Description: "Stores a new template of an app as a draft. Nothing is sent with it until publish_template makes it live. To change the words of a built-in template for the app, create one of the same name with its content from list_builtin_templates.",
				Fields: map[string]string{
					"name":    "The name by which the app sends it, such as order.shipped.",
					"content": "The category, the channels and the texts.",
				},
			},
			"UpdateTemplate": {
				Annotations: write, Required: []string{"revision", "content"},
				Description: "Replaces the whole draft of a template. Read it with get_template, change what should change and give all of it back. The live version goes on being sent until publish_template.",
				Fields: map[string]string{
					"revision": templateRevision,
					"content":  "All of the draft: a text or a channel that is left out is removed.",
				},
			},
			"PreviewTemplate": {
				Annotations: read, Required: []string{"content"},
				Description: "Shows what the given content would say on each channel with sample data, and what is wrong with it. It saves nothing and sends nothing.",
				Fields: map[string]string{
					"locale": "The language to show, such as zh-CN. Empty is the app's.",
					"data":   "Sample values of the placeholders, by name.",
				},
			},
			"PublishTemplate": {
				Annotations: write, Required: []string{"revision"},
				Description: "Makes the draft of a template live as a new version: the app's notifications use it from then on. preview_template shows what it says, and rollback_template goes back.",
				Fields:      map[string]string{"revision": templateRevision},
			},
			"RollbackTemplate": {
				Annotations: write, Required: []string{"version"},
				Description: "Makes an earlier version of a template live again at once, or none. Without a live version the app gets the built-in template of the name, if there is one, and cannot send it otherwise. The draft stays.",
				Fields:      map[string]string{"version": "A published version, from list_template_versions, or 0 for none."},
			},
			"SendTest": {
				Annotations: write, Required: []string{"requestId", "channel", "address"},
				Description: "Sends the draft or a version of a template once, as a real message on one channel, to the given address, and answers with what the provider said. It makes no notification.",
				Fields: map[string]string{
					"requestId": requestID,
					"revision":  "With version 0, the draft's revision, from get_template.",
					"locale":    "The language to send. Empty is the app's.",
					"data":      "Values of the placeholders, by name.",
				},
			},

			"ListAuditEvents": {Description: "Lists who changed what in bell, the newest first: changes of apps, keys, channels and templates, tests, and deliveries sent again."},
		},
	}
}

// New returns the endpoint. gateway serves AdminService over HTTP/JSON, and
// authenticate lets through those who signed in to the console's app.
func New(gateway http.Handler, authenticate func(http.Handler) http.Handler, version string, logger *slog.Logger) (http.Handler, error) {
	tools, err := service().Tools()
	if err != nil {
		return nil, err
	}
	return httptools.New(httptools.Config{
		Handler: gateway, Tools: tools, Authenticate: authenticate,
		Server: dock.Options{Name: "bell", Version: version, Instructions: instructions, Logger: logger},
	})
}
