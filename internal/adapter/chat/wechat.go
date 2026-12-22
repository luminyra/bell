package chat

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/luminyra/bell/internal/application/notifications"
)

// WeChatConfig configures a WeChat Official Account that sends template
// messages: a verified service account with the template message feature.
type WeChatConfig struct {
	// Enabled sends through WeChat. One not enabled sends nothing, and its
	// other settings are not checked.
	Enabled bool `toml:"enabled"`
	// AppID and AppSecret are the Official Account's. With the same AppID in
	// one of the app's WeChat providers at ward, users who signed in inside
	// WeChat are reached by the openid that ward has.
	AppID     string `toml:"app_id"`
	AppSecret string `toml:"app_secret" secret:"true"`
	// Endpoint is the API's URL. Empty is https://api.weixin.qq.com.
	Endpoint string `toml:"endpoint"`
}

// Validate reports an invalid configuration.
func (c WeChatConfig) Validate() error {
	if c.AppID == "" || c.AppSecret == "" {
		return errors.New("needs app_id and app_secret")
	}
	return validEndpoint("endpoint", c.Endpoint)
}

// WeChat sends the template messages of an Official Account.
type WeChat struct {
	config WeChatConfig
	client *http.Client
	tokens *tokens
}

// NewWeChat returns the sender of c.
func NewWeChat(c WeChatConfig, o Options) (*WeChat, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	w := &WeChat{config: c, client: o.client()}
	w.tokens = &tokens{fetch: w.token, now: o.now}
	return w, nil
}

type weChatAnswer struct {
	ErrCode int    `json:"errcode"`
	ErrMsg  string `json:"errmsg"`
}

func (a weChatAnswer) err() error {
	switch a.ErrCode {
	case 0:
		return nil
	case -1, 45009, 45011: // busy, and over the calls of the day or minute
		return later("wechat", strconv.Itoa(a.ErrCode), a.ErrMsg)
	}
	return refused("wechat", strconv.Itoa(a.ErrCode), a.ErrMsg)
}

// Send sends m, whose Template is a template ID of the account, to the
// openid To. The ID is the msgid.
func (w *WeChat) Send(ctx context.Context, m notifications.ChatMessage) (string, error) {
	if m.Template == "" || m.To == "" {
		return "", refused("wechat", "NoTemplate", "a template message needs a template ID and an openid")
	}
	if m.URL != "" {
		if u, err := url.Parse(m.URL); err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" {
			return "", refused("wechat", "BadURL", "the page to open must be an http or https URL")
		}
	}
	type value struct {
		Value string `json:"value"`
	}
	data := make(map[string]value, len(m.Params))
	for _, p := range m.Params {
		v, err := weChatValue(p.Name, p.Value)
		if err != nil {
			return "", err
		}
		data[p.Name] = value{v}
	}
	body, err := json.Marshal(struct {
		To       string           `json:"touser"`
		Template string           `json:"template_id"`
		URL      string           `json:"url,omitempty"`
		Data     map[string]value `json:"data"`
		ID       string           `json:"client_msg_id,omitempty"`
	}{m.To, m.Template, m.URL, data, m.ID})
	if err != nil {
		return "", err
	}
	return w.tokens.use(ctx, func(token string) (string, error) {
		resp, err := postJSON(ctx, w.client, "wechat", w.endpoint()+"/cgi-bin/message/template/send?access_token="+url.QueryEscape(token), nil, body)
		if err != nil {
			return "", err
		}
		var a struct {
			weChatAnswer
			MsgID json.Number `json:"msgid"`
		}
		if err := resp.decode("wechat", &a); err != nil {
			return "", err
		}
		switch a.ErrCode {
		case 40001, 40014, 42001:
			return "", fmt.Errorf("chat: wechat: %w: %d", errStale, a.ErrCode)
		}
		return a.MsgID.String(), a.err()
	})
}

// weChatLimits are the most characters of a keyword's value, by the type
// that begins its name, such as thing in thing1.
var weChatLimits = map[string]int{"character_string": 32, "phone_number": 17, "car_number": 8, "const": 20}

// weChatThing is the most characters of a thing, WeChat's free text.
const weChatThing = 20

// weChatValue fits a value to its keyword. WeChat refuses the whole message
// for one value that is too long or holds a line break: a thing, such as a
// product's name, is cut with an ellipsis, and another type, whose value
// means nothing when cut, is refused here.
func weChatValue(name, v string) (string, error) {
	v = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, v))
	kind := strings.TrimRight(name, "0123456789")
	n := utf8.RuneCountInString(v)
	if kind == "thing" && n > weChatThing {
		return string([]rune(v)[:weChatThing-1]) + "…", nil
	}
	if most, ok := weChatLimits[kind]; ok && n > most {
		return "", refused("wechat", "TooLong", fmt.Sprintf("the value of %s has %d characters, more than the %d allowed", name, n, most))
	}
	return v, nil
}

func (w *WeChat) endpoint() string {
	return strings.TrimRight(cmp.Or(w.config.Endpoint, "https://api.weixin.qq.com"), "/")
}

// token asks for the account's stable access token, which every replica
// gets alike, and never forces a new one: that would end the others'.
func (w *WeChat) token(ctx context.Context) (string, time.Duration, error) {
	body, err := json.Marshal(map[string]string{"grant_type": "client_credential", "appid": w.config.AppID, "secret": w.config.AppSecret})
	if err != nil {
		return "", 0, err
	}
	resp, err := postJSON(ctx, w.client, "wechat", w.endpoint()+"/cgi-bin/stable_token", nil, body)
	if err != nil {
		return "", 0, err
	}
	var a struct {
		weChatAnswer
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if err := resp.decode("wechat", &a); err != nil {
		return "", 0, err
	}
	if err := a.err(); err != nil {
		return "", 0, err
	}
	return tokenOf("wechat", a.AccessToken, a.ExpiresIn)
}
