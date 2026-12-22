package chat

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/luminyra/bell/internal/application/notifications"
)

// FeishuConfig configures a company's own Feishu or Lark app, whose bot
// sends to people, and custom group robots. Either may be left out.
type FeishuConfig struct {
	// Enabled sends through Feishu. One not enabled sends nothing, and its
	// other settings are not checked.
	Enabled   bool   `toml:"enabled"`
	AppID     string `toml:"app_id"`
	AppSecret string `toml:"app_secret" secret:"true"`
	// Endpoint is the API's URL, and AccountsEndpoint that of the access
	// tokens. Empty are https://open.feishu.cn and https://accounts.feishu.cn;
	// Lark's are https://open.larksuite.com and https://accounts.larksuite.com.
	Endpoint         string `toml:"endpoint"`
	AccountsEndpoint string `toml:"accounts_endpoint"`
	// Groups are the custom group robots by the name that Send gives.
	Groups map[string]Robot `toml:"groups"`
}

// People reports whether an app that sends to people is configured.
func (c FeishuConfig) People() bool { return c.AppID != "" }

// Validate reports an invalid configuration.
func (c FeishuConfig) Validate() error {
	switch {
	case someButNotAll(c.AppID, c.AppSecret):
		return errors.New("needs app_id and app_secret together to send to people")
	case !c.People() && len(c.Groups) == 0:
		return errors.New("needs app_id and app_secret, or groups")
	case (c.Endpoint == "") != (c.AccountsEndpoint == ""):
		return errors.New("needs endpoint and accounts_endpoint together, of Feishu or of Lark")
	}
	return errors.Join(validEndpoint("endpoint", c.Endpoint), validEndpoint("accounts_endpoint", c.AccountsEndpoint), validRobots(c.Groups, true))
}

// The limits Feishu documents.
var (
	feishuRobotLimits  = []limit{{5, time.Second}, {100, time.Minute}}
	feishuPersonLimits = []limit{{5, time.Second}}
)

const (
	feishuRobotBody = 20 << 10  // bytes of a request to a robot
	feishuAppBody   = 150 << 10 // bytes of a request with a text message
)

// Feishu sends text messages through Feishu or Lark.
type Feishu struct {
	config FeishuConfig
	client *http.Client
	tokens *tokens
	robots pace
	people pace
	now    func() time.Time
}

// NewFeishu returns the sender of c.
func NewFeishu(c FeishuConfig, o Options) (*Feishu, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	f := &Feishu{config: c, client: o.client(), now: o.now}
	f.tokens = &tokens{fetch: f.token, now: o.now}
	var err1, err2 error
	f.robots, err1 = o.pace("feishu.robot", feishuRobotLimits...)
	f.people, err2 = o.pace("feishu.person", feishuPersonLimits...)
	return f, errors.Join(err1, err2)
}

type feishuAnswer struct {
	Code int64  `json:"code"`
	Msg  string `json:"msg"`
}

func (a feishuAnswer) err() error {
	code := strconv.FormatInt(a.Code, 10)
	switch a.Code {
	case 0:
		return nil
	case 99991400, 230020, 11232, 11233, 11247, // rate limits
		230049, 18121, // the same message is still being sent
		1500, 2200, 5000: // failures inside Feishu
		return later("feishu", code, a.Msg)
	}
	return refused("feishu", code, a.Msg)
}

// decodeFeishu reads an answer whose body says what went wrong, which it
// does with a status of 400 too.
func decodeFeishu(resp answer, v any) error {
	if resp.status == http.StatusTooManyRequests {
		return later("feishu", "429", string(resp.body))
	}
	return resp.decode("feishu", v)
}

// Send sends m to the person as the app's bot, or to the group through its
// robot. The ID is the message_id of a message to a person; a robot gives
// none.
func (f *Feishu) Send(ctx context.Context, m notifications.ChatMessage) (string, error) {
	if m.Group != "" {
		return "", f.sendGroup(ctx, m)
	}
	if !f.config.People() {
		return "", noPeople("feishu")
	}
	content, err := json.Marshal(map[string]string{"text": m.Text})
	if err != nil {
		return "", err
	}
	body, err := json.Marshal(map[string]string{"receive_id": m.To, "msg_type": "text", "content": string(content), "uuid": m.ID})
	if err != nil {
		return "", err
	}
	if len(body) > feishuAppBody {
		return "", tooLong("feishu", len(body), feishuAppBody)
	}
	if err := f.people.wait(ctx, f.config.AppID+"/"+m.To); err != nil {
		return "", err
	}
	return f.tokens.use(ctx, func(token string) (string, error) {
		resp, err := postJSON(ctx, f.client, "feishu", f.endpoint()+"/open-apis/im/v1/messages?receive_id_type=open_id",
			http.Header{"Authorization": {"Bearer " + token}}, body)
		if err != nil {
			return "", err
		}
		var a struct {
			feishuAnswer
			Data struct {
				MessageID string `json:"message_id"`
			} `json:"data"`
		}
		if err := decodeFeishu(resp, &a); err != nil {
			return "", err
		}
		switch a.Code {
		case 99991661, 99991663, 99991665, 99991671:
			return "", fmt.Errorf("chat: feishu: %w: %d", errStale, a.Code)
		}
		return a.Data.MessageID, a.err()
	})
}

func (f *Feishu) sendGroup(ctx context.Context, m notifications.ChatMessage) error {
	robot, ok := f.config.Groups[m.Group]
	if !ok {
		return noGroup("feishu", m.Group)
	}
	message := map[string]any{"msg_type": "text", "content": map[string]string{"text": m.Text}}
	if robot.Secret != "" {
		stamp := f.now().Unix()
		message["timestamp"], message["sign"] = strconv.FormatInt(stamp, 10), FeishuSign(robot.Secret, stamp)
	}
	body, err := json.Marshal(message)
	if err != nil {
		return err
	}
	if len(body) > feishuRobotBody {
		return tooLong("feishu", len(body), feishuRobotBody)
	}
	if err := f.robots.wait(ctx, robotKey(robot)); err != nil {
		return err
	}
	resp, err := postJSON(ctx, f.client, "feishu", robot.URL, nil, body)
	if err != nil {
		return err
	}
	var a feishuAnswer
	if err := decodeFeishu(resp, &a); err != nil {
		return err
	}
	return a.err()
}

// FeishuSign returns the sign of a custom robot's message made at stamp in
// Unix seconds: the base64 HMAC-SHA256, keyed with the timestamp, a line
// feed and the secret, of nothing. The robot refuses a timestamp more than
// an hour from its clock.
func FeishuSign(secret string, stamp int64) string {
	mac := hmac.New(sha256.New, []byte(strconv.FormatInt(stamp, 10)+"\n"+secret))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func (f *Feishu) endpoint() string {
	return strings.TrimRight(cmp.Or(f.config.Endpoint, "https://open.feishu.cn"), "/")
}

func (f *Feishu) token(ctx context.Context) (string, time.Duration, error) {
	form := url.Values{"grant_type": {"client_credentials"}, "client_id": {f.config.AppID}, "client_secret": {f.config.AppSecret}}
	target := strings.TrimRight(cmp.Or(f.config.AccountsEndpoint, "https://accounts.feishu.cn"), "/") + "/oauth/v3/token"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, strings.NewReader(form.Encode()))
	if err != nil {
		return "", 0, refused("feishu", "BadURL", "the accounts_endpoint is invalid")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := do(f.client, "feishu", req)
	if err != nil {
		return "", 0, err
	}
	var a struct {
		Code        int64  `json:"code"`
		Description string `json:"error_description"`
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if err := decodeFeishu(resp, &a); err != nil {
		return "", 0, err
	}
	if a.Code != 0 {
		return "", 0, feishuAnswer{Code: a.Code, Msg: a.Description}.err()
	}
	return tokenOf("feishu", a.AccessToken, a.ExpiresIn)
}
