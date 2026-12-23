import type { Channel } from "./api";

// What a channel needs under an app's [[apps]] table in bell's configuration,
// as deploy/bell.toml has it. The inbox needs nothing.
export const setups: Partial<Record<Channel, string>> = {
  CHANNEL_EMAIL: `email = { addr = "smtp.example.com:587", security = "starttls", from = "Example <noreply@example.com>" }`,
  CHANNEL_SMS: `sms.aliyun = { access_key_id = "...", access_key_secret = "...", sign_name = "..." }`,
  CHANNEL_PUSH: `push = {}`,
  CHANNEL_WEBHOOK: `webhook = { enabled = true, url = "https://shop.example.com/hooks/bell", secrets = ["whsec_..."] }`,
  CHANNEL_WECOM: `[apps.wecom]\nenabled = true\ncorp_id = "ww..."\nagent_id = 1000002\nsecret = "..."`,
  CHANNEL_DINGTALK: `[apps.dingtalk]\nenabled = true\nclient_id = "ding..."\nclient_secret = "..."\nrobot_code = "ding..."`,
  CHANNEL_FEISHU: `[apps.feishu]\nenabled = true\napp_id = "cli_..."\napp_secret = "..."`,
  CHANNEL_WECHAT: `[apps.wechat]\nenabled = true\napp_id = "wx..."\napp_secret = "..."`,
};
