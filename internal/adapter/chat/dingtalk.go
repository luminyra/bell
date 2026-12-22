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
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/luminyra/bell/internal/application/notifications"
)

// DingTalkConfig configures a company's own DingTalk app, whose robot sends
// to people, and custom group robots. Either may be left out.
type DingTalkConfig struct {
	// Enabled sends through DingTalk. One not enabled sends nothing, and its
	// other settings are not checked.
	Enabled bool `toml:"enabled"`
	// ClientID and ClientSecret are the app's, once called AppKey and
	// AppSecret, and RobotCode names its robot.
	ClientID     string `toml:"client_id"`
	ClientSecret string `toml:"client_secret" secret:"true"`
	RobotCode    string `toml:"robot_code"`
	// Endpoint is the API's URL. Empty is https://api.dingtalk.com; DingTalk
	// International's is https://api.dingtalk.io.
	Endpoint string `toml:"endpoint"`
	// Groups are the custom group robots by the name that Send gives.
	Groups map[string]Robot `toml:"groups"`
}

// People reports whether an app that sends to people is configured.
func (c DingTalkConfig) People() bool { return c.ClientID != "" }

// Validate reports an invalid configuration.
func (c DingTalkConfig) Validate() error {
	switch {
	case someButNotAll(c.ClientID, c.ClientSecret, c.RobotCode):
		return errors.New("needs client_id, client_secret and robot_code together to send to people")
	case !c.People() && len(c.Groups) == 0:
		return errors.New("needs client_id, client_secret and robot_code, or groups")
	}
	return errors.Join(validEndpoint("endpoint", c.Endpoint), validRobots(c.Groups, true))
}

// dingTalkRobotLimit is what DingTalk documents. A robot over it is blocked
// for ten minutes.
var dingTalkRobotLimit = limit{20, time.Minute}

// DingTalk sends text messages through DingTalk.
type DingTalk struct {
	config DingTalkConfig
	client *http.Client
	tokens *tokens
	robots pace
	now    func() time.Time
}

// NewDingTalk returns the sender of c.
func NewDingTalk(c DingTalkConfig, o Options) (*DingTalk, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	d := &DingTalk{config: c, client: o.client(), now: o.now}
	d.tokens = &tokens{fetch: d.token, now: o.now}
	var err error
	d.robots, err = o.pace("dingtalk.robot", dingTalkRobotLimit)
	return d, err
}

// Send sends m to the person as the app's robot, or to the group through
// its own. The ID is the processQueryKey of a message to a person; a group
// robot gives none.
func (d *DingTalk) Send(ctx context.Context, m notifications.ChatMessage) (string, error) {
	if m.Group != "" {
		return "", d.sendGroup(ctx, m)
	}
	if !d.config.People() {
		return "", noPeople("dingtalk")
	}
	param, err := json.Marshal(map[string]string{"content": m.Text})
	if err != nil {
		return "", err
	}
	body, err := json.Marshal(map[string]any{
		"robotCode": d.config.RobotCode, "userIds": []string{m.To}, "msgKey": "sampleText", "msgParam": string(param),
	})
	if err != nil {
		return "", err
	}
	return d.tokens.use(ctx, func(token string) (string, error) {
		resp, err := postJSON(ctx, d.client, "dingtalk", d.endpoint()+"/v1.0/robot/oToMessages/batchSend",
			http.Header{"X-Acs-Dingtalk-Access-Token": {token}}, body)
		if err != nil {
			return "", err
		}
		if resp.status != http.StatusOK {
			return "", dingTalkError(resp)
		}
		var a struct {
			ProcessQueryKey string   `json:"processQueryKey"`
			Invalid         []string `json:"invalidStaffIdList"`
			Controlled      []string `json:"flowControlledStaffIdList"`
		}
		if err := resp.decode("dingtalk", &a); err != nil {
			return "", err
		}
		switch {
		case len(a.Invalid) > 0:
			return "", refused("dingtalk", "invalidStaffIdList", "the user ID is invalid")
		case len(a.Controlled) > 0:
			return "", later("dingtalk", "flowControlledStaffIdList", "the user has had too many messages")
		}
		return a.ProcessQueryKey, nil
	})
}

// dingTalkBusy are the codes of a call that was limited or failed inside
// DingTalk, besides those that name a QPS.
var dingTalkBusy = []string{
	"send.bytoken.toofast", "send.too.fast", "too.many.group", "too.many.people", "request.too.fast", "request.too.tast", "system.error",
}

// decodeDingTalk reads an answer. One that is not JSON, whatever its status,
// may pass: DingTalk answers an address over its limit with a page.
func decodeDingTalk(resp answer, v any) error {
	if json.Unmarshal(resp.body, v) != nil {
		return later("dingtalk", strconv.Itoa(resp.status), string(resp.body))
	}
	return resp.decode("dingtalk", v)
}

// dingTalkError reads the refusal of a v1.0 API: {"code", "message"} with a
// status of 400 or more.
func dingTalkError(resp answer) error {
	var e struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if err := decodeDingTalk(resp, &e); err != nil {
		return err
	}
	code := strings.ToLower(e.Code)
	switch {
	case code == "invalidauthentication" || code == "invalidparameter.token.invalid":
		return fmt.Errorf("chat: dingtalk: %w: %s", errStale, e.Code)
	case code == "" || strings.Contains(code, "qps") || slices.Contains(dingTalkBusy, code):
		return later("dingtalk", cmp.Or(e.Code, strconv.Itoa(resp.status)), e.Message)
	}
	return refused("dingtalk", e.Code, e.Message)
}

func (d *DingTalk) sendGroup(ctx context.Context, m notifications.ChatMessage) error {
	robot, ok := d.config.Groups[m.Group]
	if !ok {
		return noGroup("dingtalk", m.Group)
	}
	if err := d.robots.wait(ctx, robotKey(robot)); err != nil {
		return err
	}
	target := robot.URL
	if robot.Secret != "" {
		u, err := url.Parse(robot.URL)
		if err != nil {
			return refused("dingtalk", "BadURL", "the robot's URL is invalid")
		}
		stamp := d.now().UnixMilli()
		q := u.Query()
		q.Set("timestamp", strconv.FormatInt(stamp, 10))
		q.Set("sign", DingTalkSign(robot.Secret, stamp))
		u.RawQuery = q.Encode()
		target = u.String()
	}
	body, err := json.Marshal(map[string]any{"msgtype": "text", "text": map[string]string{"content": m.Text}, "msgUuid": m.ID})
	if err != nil {
		return err
	}
	resp, err := postJSON(ctx, d.client, "dingtalk", target, nil, body)
	if err != nil {
		return err
	}
	// errcode is a number, or one in quotes as in an example of DingTalk's
	// documentation. An address over its limit gets an answer without one.
	var a struct {
		ErrCode json.Number `json:"errcode"`
		ErrMsg  string      `json:"errmsg"`
	}
	if err := decodeDingTalk(resp, &a); err != nil {
		return err
	}
	switch code := a.ErrCode.String(); code {
	case "0":
		return nil
	case "", "-1", "410100", "130101": // busy, or the robot's rate limit
		return later("dingtalk", cmp.Or(code, "NoCode"), a.ErrMsg)
	default:
		if n, err := strconv.Atoi(code); err == nil && 90001 <= n && n <= 90017 {
			// Calls are turned away for a while, after too many.
			return later("dingtalk", code, a.ErrMsg)
		}
		return refused("dingtalk", code, a.ErrMsg)
	}
}

// DingTalkSign returns the sign of a custom robot's request made at stamp in
// Unix milliseconds: the base64 HMAC-SHA256, keyed with the secret, of the
// timestamp, a line feed and the secret. The robot refuses a timestamp more
// than an hour from its clock.
func DingTalkSign(secret string, stamp int64) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(strconv.FormatInt(stamp, 10) + "\n" + secret))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func (d *DingTalk) endpoint() string {
	return strings.TrimRight(cmp.Or(d.config.Endpoint, "https://api.dingtalk.com"), "/")
}

func (d *DingTalk) token(ctx context.Context) (string, time.Duration, error) {
	body, err := json.Marshal(map[string]string{"appKey": d.config.ClientID, "appSecret": d.config.ClientSecret})
	if err != nil {
		return "", 0, err
	}
	resp, err := postJSON(ctx, d.client, "dingtalk", d.endpoint()+"/v1.0/oauth2/accessToken", nil, body)
	if err != nil {
		return "", 0, err
	}
	if resp.status != http.StatusOK {
		err := dingTalkError(resp)
		if errors.Is(err, errStale) {
			// Here it is the app's credentials that are not taken.
			err = refused("dingtalk", "InvalidAuthentication", "the app's client_id or client_secret is wrong")
		}
		return "", 0, err
	}
	var a struct {
		AccessToken string `json:"accessToken"`
		ExpireIn    int64  `json:"expireIn"`
	}
	if err := resp.decode("dingtalk", &a); err != nil {
		return "", 0, err
	}
	return tokenOf("dingtalk", a.AccessToken, a.ExpireIn)
}
