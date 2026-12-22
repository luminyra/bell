package chat

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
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

// WeComConfig configures a WeCom company's own app, which sends to people,
// and group robots. Either may be left out.
type WeComConfig struct {
	// Enabled sends through WeCom. One not enabled sends nothing, and its
	// other settings are not checked.
	Enabled bool `toml:"enabled"`
	// CorpID is the company's ID, AgentID the app's and Secret the app's
	// secret.
	CorpID  string `toml:"corp_id"`
	AgentID int64  `toml:"agent_id"`
	Secret  string `toml:"secret" secret:"true"`
	// Endpoint is the API's URL. Empty is https://qyapi.weixin.qq.com.
	Endpoint string `toml:"endpoint"`
	// Groups are the group robots by the name that Send gives.
	Groups map[string]Robot `toml:"groups"`
}

// People reports whether an app that sends to people is configured.
func (c WeComConfig) People() bool { return c.CorpID != "" }

// Validate reports an invalid configuration.
func (c WeComConfig) Validate() error {
	agent := ""
	if c.AgentID != 0 {
		agent = strconv.FormatInt(c.AgentID, 10)
	}
	switch {
	case someButNotAll(c.CorpID, agent, c.Secret) || c.AgentID < 0:
		return errors.New("needs corp_id, agent_id and secret together to send to people")
	case !c.People() && len(c.Groups) == 0:
		return errors.New("needs corp_id, agent_id and secret, or groups")
	}
	return errors.Join(validEndpoint("endpoint", c.Endpoint), validRobots(c.Groups, false))
}

// The limits WeCom documents. Messages to a person beyond theirs are
// dropped without an error.
var (
	weComRobotLimit   = limit{20, time.Minute}
	weComPersonLimits = []limit{{30, time.Minute}, {1000, time.Hour}}
)

// weComText is the most bytes of a text message.
const weComText = 2048

// WeCom sends text messages through WeCom.
type WeCom struct {
	config WeComConfig
	client *http.Client
	tokens *tokens
	robots pace
	people pace
}

// NewWeCom returns the sender of c.
func NewWeCom(c WeComConfig, o Options) (*WeCom, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	w := &WeCom{config: c, client: o.client()}
	w.tokens = &tokens{fetch: w.token, now: o.now}
	var err1, err2 error
	w.robots, err1 = o.pace("wecom.robot", weComRobotLimit)
	w.people, err2 = o.pace("wecom.person", weComPersonLimits...)
	return w, errors.Join(err1, err2)
}

// weComRetryable are the codes that a later attempt may get past: busy, and
// too many calls, in all or at once.
func weComRetryable(code int) bool { return code == -1 || code == 45009 || code == 45033 }

type weComAnswer struct {
	ErrCode int    `json:"errcode"`
	ErrMsg  string `json:"errmsg"`
}

func (a weComAnswer) err() error {
	switch {
	case a.ErrCode == 0:
		return nil
	case weComRetryable(a.ErrCode):
		return later("wecom", strconv.Itoa(a.ErrCode), a.ErrMsg)
	}
	return refused("wecom", strconv.Itoa(a.ErrCode), a.ErrMsg)
}

// Send sends m to the person, or to the group through its robot. The ID is
// the msgid of a message to a person; a robot gives none.
func (w *WeCom) Send(ctx context.Context, m notifications.ChatMessage) (string, error) {
	if len(m.Text) > weComText {
		return "", tooLong("wecom", len(m.Text), weComText)
	}
	if m.Group != "" {
		robot, ok := w.config.Groups[m.Group]
		if !ok {
			return "", noGroup("wecom", m.Group)
		}
		if err := w.robots.wait(ctx, robotKey(robot)); err != nil {
			return "", err
		}
		body, err := json.Marshal(map[string]any{"msgtype": "text", "text": map[string]string{"content": m.Text}})
		if err != nil {
			return "", err
		}
		resp, err := postJSON(ctx, w.client, "wecom", robot.URL, nil, body)
		if err != nil {
			return "", err
		}
		var a weComAnswer
		if err := resp.decode("wecom", &a); err != nil {
			return "", err
		}
		return "", a.err()
	}
	if !w.config.People() {
		return "", noPeople("wecom")
	}
	if err := w.people.wait(ctx, w.config.CorpID+"/"+strconv.FormatInt(w.config.AgentID, 10)+"/"+strings.ToLower(m.To)); err != nil {
		return "", err
	}
	body, err := json.Marshal(map[string]any{
		"touser": m.To, "msgtype": "text", "agentid": w.config.AgentID, "text": map[string]string{"content": m.Text},
	})
	if err != nil {
		return "", err
	}
	return w.tokens.use(ctx, func(token string) (string, error) {
		resp, err := postJSON(ctx, w.client, "wecom", w.endpoint()+"/cgi-bin/message/send?access_token="+url.QueryEscape(token), nil, body)
		if err != nil {
			return "", err
		}
		var a struct {
			weComAnswer
			InvalidUser    string `json:"invaliduser"`
			UnlicensedUser string `json:"unlicenseduser"`
			MsgID          string `json:"msgid"`
		}
		if err := resp.decode("wecom", &a); err != nil {
			return "", err
		}
		switch {
		case a.ErrCode == 40014 || a.ErrCode == 42001:
			return "", fmt.Errorf("chat: wecom: %w: %d", errStale, a.ErrCode)
		case a.ErrCode != 0:
			return "", a.err()
		case a.InvalidUser != "":
			return "", refused("wecom", "invaliduser", "the user does not exist or cannot see the app")
		case a.UnlicensedUser != "":
			return "", refused("wecom", "unlicenseduser", "the user has no license for the API")
		}
		return a.MsgID, nil
	})
}

func (w *WeCom) endpoint() string {
	return strings.TrimRight(cmp.Or(w.config.Endpoint, "https://qyapi.weixin.qq.com"), "/")
}

func (w *WeCom) token(ctx context.Context) (string, time.Duration, error) {
	query := url.Values{"corpid": {w.config.CorpID}, "corpsecret": {w.config.Secret}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, w.endpoint()+"/cgi-bin/gettoken?"+query.Encode(), nil)
	if err != nil {
		return "", 0, refused("wecom", "BadURL", "the endpoint is invalid")
	}
	resp, err := do(w.client, "wecom", req)
	if err != nil {
		return "", 0, err
	}
	var a struct {
		weComAnswer
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
	}
	if err := resp.decode("wecom", &a); err != nil {
		return "", 0, err
	}
	if err := a.err(); err != nil {
		return "", 0, err
	}
	return tokenOf("wecom", a.AccessToken, a.ExpiresIn)
}

// tokenOf checks an answer with an access token.
func tokenOf(platform, token string, seconds int64) (string, time.Duration, error) {
	if token == "" || seconds <= 0 {
		return "", 0, later(platform, "NoToken", "the answer holds no access token")
	}
	return token, time.Duration(seconds) * time.Second, nil
}

// robotKey names a robot in the shared counters of its limit without its
// URL, which is a credential. Apps of bell that share a robot share its
// limit.
func robotKey(r Robot) string {
	sum := sha256.Sum256([]byte(r.URL))
	return hex.EncodeToString(sum[:16])
}
