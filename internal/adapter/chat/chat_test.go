package chat_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luminyra/bell/internal/adapter/chat"
	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/hail/bot"
)

// platform is a fake of a platform's API. Each path answers with the first
// of its answers, the last one staying.
type platform struct {
	*httptest.Server
	mu      sync.Mutex
	answers map[string][]reply
	got     []call
}

type reply struct {
	status int
	body   string
}

type call struct {
	path, query string
	header      http.Header
	body        map[string]any
	form        string
}

func fake(t *testing.T, answers map[string][]reply) *platform {
	t.Helper()
	p := &platform{answers: answers}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		c := call{path: r.URL.Path, query: r.URL.RawQuery, header: r.Header, form: string(b)}
		_ = json.Unmarshal(b, &c.body)
		p.mu.Lock()
		defer p.mu.Unlock()
		p.got = append(p.got, c)
		list := p.answers[r.URL.Path]
		if len(list) == 0 {
			http.NotFound(w, r)
			return
		}
		if len(list) > 1 {
			p.answers[r.URL.Path] = list[1:]
		}
		w.WriteHeader(list[0].status)
		_, _ = io.WriteString(w, list[0].body)
	}))
	t.Cleanup(p.Close)
	return p
}

func ok(bodies ...string) []reply {
	var out []reply
	for _, b := range bodies {
		out = append(out, reply{200, b})
	}
	return out
}

func (p *platform) calls(path string) []call {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []call
	for _, c := range p.got {
		if c.path == path {
			out = append(out, c)
		}
	}
	return out
}

var clock = func() time.Time { return time.Unix(1700000000, 0) }

const (
	wecomToken    = "/cgi-bin/gettoken"
	wecomSend     = "/cgi-bin/message/send"
	robotPath     = "/robot"
	dingToken     = "/v1.0/oauth2/accessToken"
	dingSend      = "/v1.0/robot/oToMessages/batchSend"
	feishuToken   = "/oauth/v3/token"
	feishuSend    = "/open-apis/im/v1/messages"
	wechatToken   = "/cgi-bin/stable_token"
	wechatSend    = "/cgi-bin/message/template/send"
	robotSecret   = "SEC-robot"
	appSecret     = "app-secret"
	robotKeyInURL = "robot-key-0123456789"
)

func sender[T chat.Sender](t *testing.T) func(s T, err error) chat.Sender {
	return func(s T, err error) chat.Sender {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
}

func groups(p *platform, secret string) map[string]chat.Robot {
	return map[string]chat.Robot{"ops": {URL: p.URL + robotPath + "?key=" + robotKeyInURL, Secret: secret}}
}

func wecom(t *testing.T, p *platform, o chat.Options) chat.Sender {
	t.Helper()
	return sender[*chat.WeCom](t)(chat.NewWeCom(chat.WeComConfig{CorpID: "ww1", AgentID: 1000002, Secret: appSecret, Endpoint: p.URL + "/", Groups: groups(p, "")}, o))
}

func dingtalk(t *testing.T, p *platform, o chat.Options) chat.Sender {
	t.Helper()
	return sender[*chat.DingTalk](t)(chat.NewDingTalk(chat.DingTalkConfig{ClientID: "ding1", ClientSecret: appSecret, RobotCode: "dingrobot", Endpoint: p.URL, Groups: groups(p, robotSecret)}, o))
}

func feishu(t *testing.T, p *platform, o chat.Options) chat.Sender {
	t.Helper()
	return sender[*chat.Feishu](t)(chat.NewFeishu(chat.FeishuConfig{AppID: "cli_1", AppSecret: appSecret, Endpoint: p.URL, AccountsEndpoint: p.URL, Groups: groups(p, robotSecret)}, o))
}

func wechat(t *testing.T, p *platform, o chat.Options) chat.Sender {
	t.Helper()
	return sender[*chat.WeChat](t)(chat.NewWeChat(chat.WeChatConfig{AppID: "wx1", AppSecret: appSecret, Endpoint: p.URL}, o))
}

func at(m map[string]any, path string) any {
	var v any = m
	for k := range strings.SplitSeq(path, ".") {
		mm, _ := v.(map[string]any)
		v = mm[k]
	}
	return v
}

func want(t *testing.T, body map[string]any, wants map[string]any) {
	t.Helper()
	for _, k := range slices.Sorted(maps.Keys(wants)) {
		if got := at(body, k); got != wants[k] {
			t.Errorf("%s = %v, want %v", k, got, wants[k])
		}
	}
}

func TestWeCom(t *testing.T) {
	p := fake(t, map[string][]reply{
		wecomToken: ok(`{"errcode":0,"access_token":"T1","expires_in":7200}`),
		wecomSend:  ok(`{"errcode":0,"errmsg":"ok","msgid":"M1"}`),
		robotPath:  ok(`{"errcode":0,"errmsg":"ok"}`),
	})
	s := wecom(t, p, chat.Options{})
	id, err := s.Send(t.Context(), notifications.ChatMessage{ID: "d1", To: "zhangsan", Text: "你好"})
	if err != nil || id != "M1" {
		t.Fatalf("%q %v", id, err)
	}
	if got := p.calls(wecomToken); len(got) != 1 || got[0].query != "corpid=ww1&corpsecret="+appSecret {
		t.Errorf("token: %+v", got)
	}
	c := p.calls(wecomSend)[0]
	want(t, c.body, map[string]any{"touser": "zhangsan", "msgtype": "text", "agentid": 1000002.0, "text.content": "你好"})
	if c.query != "access_token=T1" {
		t.Errorf("query: %s", c.query)
	}
	if id, err := s.Send(t.Context(), notifications.ChatMessage{Group: "ops", Text: "down"}); err != nil || id != "" {
		t.Fatalf("group: %q %v", id, err)
	}
	c = p.calls(robotPath)[0]
	want(t, c.body, map[string]any{"msgtype": "text", "text.content": "down"})
	if c.query != "key="+robotKeyInURL {
		t.Errorf("robot: %s", c.query)
	}
	// A text over 2048 bytes is refused, not cut by WeCom.
	if _, err := s.Send(t.Context(), notifications.ChatMessage{To: "z", Text: strings.Repeat("好", 683)}); !errors.Is(err, chat.ErrRefused) {
		t.Errorf("too long: %v", err)
	}
	if len(p.calls(wecomSend)) != 1 {
		t.Error("sent a text that is too long")
	}
}

func TestDingTalk(t *testing.T) {
	p := fake(t, map[string][]reply{
		dingToken: ok(`{"accessToken":"T1","expireIn":7200}`),
		dingSend:  ok(`{"processQueryKey":"Q1","invalidStaffIdList":[],"flowControlledStaffIdList":[]}`),
		robotPath: ok(`{"errcode":"0","errmsg":"ok"}`),
	})
	s := dingtalk(t, p, chat.Options{Now: clock})
	id, err := s.Send(t.Context(), notifications.ChatMessage{ID: "d1", To: "manager1", Text: `say "hi"`})
	if err != nil || id != "Q1" {
		t.Fatalf("%q %v", id, err)
	}
	want(t, p.calls(dingToken)[0].body, map[string]any{"appKey": "ding1", "appSecret": appSecret})
	c := p.calls(dingSend)[0]
	want(t, c.body, map[string]any{"robotCode": "dingrobot", "msgKey": "sampleText", "msgParam": `{"content":"say \"hi\""}`})
	if ids, _ := c.body["userIds"].([]any); len(ids) != 1 || ids[0] != "manager1" || c.header.Get("X-Acs-Dingtalk-Access-Token") != "T1" {
		t.Errorf("%v %v", ids, c.header)
	}
	if _, err := s.Send(t.Context(), notifications.ChatMessage{ID: "d2", Group: "ops", Text: "down"}); err != nil {
		t.Fatal(err)
	}
	c = p.calls(robotPath)[0]
	want(t, c.body, map[string]any{"msgtype": "text", "text.content": "down", "msgUuid": "d2"})
	// The signature is that of hail/bot, an independent implementation.
	reference, err := bot.SignDingTalk(p.URL+robotPath, robotSecret, clock())
	if err != nil {
		t.Fatal(err)
	}
	wantSign := httptest.NewRequestWithContext(t.Context(), http.MethodPost, reference, nil).URL.Query().Get("sign")
	if got := chat.DingTalkSign(robotSecret, clock().UnixMilli()); got != wantSign {
		t.Errorf("sign: %s, want %s", got, wantSign)
	}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/?"+c.query, nil)
	q := req.URL.Query()
	if q.Get("sign") != wantSign || q.Get("timestamp") != "1700000000000" || q.Get("key") != robotKeyInURL {
		t.Errorf("query: %s", c.query)
	}
}

func TestFeishu(t *testing.T) {
	p := fake(t, map[string][]reply{
		feishuToken: ok(`{"code":0,"access_token":"T1","token_type":"Bearer","expires_in":7200}`),
		feishuSend:  ok(`{"code":0,"msg":"success","data":{"message_id":"om_1"}}`),
		robotPath:   ok(`{"StatusCode":0,"StatusMessage":"success","code":0,"data":{},"msg":"success"}`),
	})
	s := feishu(t, p, chat.Options{Now: clock})
	id, err := s.Send(t.Context(), notifications.ChatMessage{ID: "d1", To: "ou_1", Text: "line\n2"})
	if err != nil || id != "om_1" {
		t.Fatalf("%q %v", id, err)
	}
	if got := p.calls(feishuToken)[0].form; got != "client_id=cli_1&client_secret="+appSecret+"&grant_type=client_credentials" {
		t.Errorf("token: %s", got)
	}
	c := p.calls(feishuSend)[0]
	want(t, c.body, map[string]any{"receive_id": "ou_1", "msg_type": "text", "content": `{"text":"line\n2"}`, "uuid": "d1"})
	if c.query != "receive_id_type=open_id" || c.header.Get("Authorization") != "Bearer T1" {
		t.Errorf("%s %v", c.query, c.header)
	}
	if _, err := s.Send(t.Context(), notifications.ChatMessage{ID: "d2", Group: "ops", Text: "down"}); err != nil {
		t.Fatal(err)
	}
	reference, err := bot.SignFeishu([]byte(`{}`), robotSecret, clock())
	if err != nil {
		t.Fatal(err)
	}
	var signed struct{ Sign string }
	if err := json.Unmarshal(reference, &signed); err != nil || signed.Sign == "" {
		t.Fatalf("%s %v", reference, err)
	}
	wantSign := signed.Sign
	want(t, p.calls(robotPath)[0].body, map[string]any{
		"msg_type": "text", "content.text": "down", "timestamp": "1700000000", "sign": wantSign,
	})
	if got := chat.FeishuSign(robotSecret, clock().Unix()); got != wantSign {
		t.Errorf("sign: %s", got)
	}
	for _, m := range []notifications.ChatMessage{{Group: "ops", Text: strings.Repeat("x", 21<<10)}, {To: "ou_1", Text: strings.Repeat("x", 151<<10)}} {
		if _, err := s.Send(t.Context(), m); !errors.Is(err, chat.ErrRefused) {
			t.Errorf("too long: %v", err)
		}
	}
}

func TestWeChat(t *testing.T) {
	p := fake(t, map[string][]reply{
		wechatToken: ok(`{"access_token":"T1","expires_in":7200}`),
		wechatSend:  ok(`{"errcode":0,"errmsg":"ok","msgid":3885283891234567}`),
	})
	s := wechat(t, p, chat.Options{})
	m := notifications.ChatMessage{
		ID: "d1", To: "o6_abc", Template: "TPL", URL: "https://shop.example/orders/1",
		Params: []notifications.Param{{Name: "thing1", Value: "一二三四五六七八九十一二三四五六七八九十多"}, {Name: "character_string2", Value: " A-1\n2 "}, {Name: "time3", Value: "2026-12-23 10:00"}},
	}
	id, err := s.Send(t.Context(), m)
	if err != nil || id != "3885283891234567" {
		t.Fatalf("%q %v", id, err)
	}
	token := p.calls(wechatToken)[0]
	want(t, token.body, map[string]any{"grant_type": "client_credential", "appid": "wx1", "secret": appSecret, "force_refresh": nil})
	want(t, p.calls(wechatSend)[0].body, map[string]any{
		"touser": "o6_abc", "template_id": "TPL", "url": "https://shop.example/orders/1", "client_msg_id": "d1",
		"data.thing1.value": "一二三四五六七八九十一二三四五六七八九…", "data.character_string2.value": "A-1 2", "data.time3.value": "2026-12-23 10:00",
	})
	for name, m := range map[string]notifications.ChatMessage{
		"keyword too long": {To: "o", Template: "T", Params: []notifications.Param{{Name: "character_string1", Value: strings.Repeat("a", 33)}}},
		"no template":      {To: "o"},
		"not a page":       {To: "o", Template: "T", URL: "javascript:alert(1)"},
	} {
		if _, err := s.Send(t.Context(), m); !errors.Is(err, chat.ErrRefused) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(p.calls(wechatSend)) != 1 {
		t.Error("sent what is refused here")
	}
}

// TestErrors checks which answers end a message and which are tried again.
func TestErrors(t *testing.T) {
	person, group := notifications.ChatMessage{ID: "d", To: "u", Text: "x", Template: "T"}, notifications.ChatMessage{ID: "d", Group: "ops", Text: "x"}
	tokens := map[string][]reply{
		wecomToken: ok(`{"errcode":0,"access_token":"T","expires_in":7200}`), dingToken: ok(`{"accessToken":"T","expireIn":7200}`),
		feishuToken: ok(`{"code":0,"access_token":"T","expires_in":7200}`), wechatToken: ok(`{"access_token":"T","expires_in":7200}`),
	}
	makers := map[string]func(*testing.T, *platform, chat.Options) chat.Sender{"wecom": wecom, "dingtalk": dingtalk, "feishu": feishu, "wechat": wechat}
	paths := map[string]string{"wecom": wecomSend, "dingtalk": dingSend, "feishu": feishuSend, "wechat": wechatSend}
	for _, c := range []struct {
		platform string
		m        notifications.ChatMessage
		reply    reply
		final    bool
	}{
		{"wecom", person, reply{200, `{"errcode":-1,"errmsg":"busy"}`}, false},
		{"wecom", person, reply{200, `{"errcode":45009,"errmsg":"limit"}`}, false},
		{"wecom", person, reply{200, `{"errcode":45033,"errmsg":"concurrent"}`}, false},
		{"wecom", person, reply{502, `<html>`}, false},
		{"wecom", person, reply{200, `<html>`}, false},
		{"wecom", person, reply{200, `{"errcode":81013,"errmsg":"nobody"}`}, true},
		{"wecom", person, reply{200, `{"errcode":0,"invaliduser":"u"}`}, true},
		{"wecom", person, reply{200, `{"errcode":0,"unlicenseduser":"u"}`}, true},
		{"wecom", group, reply{200, `{"errcode":45009,"errmsg":"limit"}`}, false},
		{"wecom", group, reply{200, `{"errcode":93000,"errmsg":"invalid webhook url"}`}, true},
		{"dingtalk", person, reply{400, `{"code":"send.too.fast","message":"slow"}`}, false},
		{"dingtalk", person, reply{403, `{"code":"Forbidden.AccessDenied.QpsLimitForApi","message":"slow"}`}, false},
		{"dingtalk", person, reply{403, `blocked`}, false},
		{"dingtalk", person, reply{500, `{"code":"system.error"}`}, false},
		{"dingtalk", person, reply{200, `{"flowControlledStaffIdList":["u"]}`}, false},
		{"dingtalk", person, reply{200, `{"invalidStaffIdList":["u"]}`}, true},
		{"dingtalk", person, reply{400, `{"code":"robot.not.exist","message":"no robot"}`}, true},
		{"dingtalk", group, reply{200, `{"errcode":410100,"errmsg":"fast"}`}, false},
		{"dingtalk", group, reply{200, `{"errcode":90001,"errmsg":"every call is turned away for now"}`}, false},
		{"dingtalk", group, reply{200, `{"errcode":"90005","errmsg":"too many calls"}`}, false},
		{"dingtalk", group, reply{200, `{"status":1111}`}, false},
		{"dingtalk", group, reply{200, `{"errcode":310000,"errmsg":"sign not match"}`}, true},
		{"feishu", person, reply{400, `{"code":99991400,"msg":"limit"}`}, false},
		{"feishu", person, reply{429, ``}, false},
		{"feishu", person, reply{400, `{"code":230020,"msg":"limit"}`}, false},
		{"feishu", person, reply{400, `{"code":230013,"msg":"no availability"}`}, true},
		{"feishu", group, reply{200, `{"code":11232,"msg":"limit"}`}, false},
		{"feishu", group, reply{200, `{"code":19021,"msg":"sign"}`}, true},
		{"wechat", person, reply{200, `{"errcode":-1,"errmsg":"busy"}`}, false},
		{"wechat", person, reply{200, `{"errcode":45009,"errmsg":"limit"}`}, false},
		{"wechat", person, reply{200, `{"errcode":43004,"errmsg":"require subscribe"}`}, true},
		{"wechat", person, reply{200, `{"errcode":40037,"errmsg":"template"}`}, true},
	} {
		path := paths[c.platform]
		if c.m.Group != "" {
			path = robotPath
		}
		answers := maps.Clone(tokens)
		answers[path] = []reply{c.reply}
		_, err := makers[c.platform](t, fake(t, answers), chat.Options{}).Send(t.Context(), c.m)
		if err == nil || errors.Is(err, chat.ErrRefused) != c.final {
			t.Errorf("%s %d %s: final = %v, want %v: %v", c.platform, c.reply.status, c.reply.body, !c.final, c.final, err)
		}
	}
}

// TestTokenRenewed checks that a token a platform no longer takes is
// replaced once within a send, and that a second refusal waits for a later
// attempt.
func TestTokenRenewed(t *testing.T) {
	m := notifications.ChatMessage{ID: "d", To: "u", Text: "x", Template: "T"}
	for name, c := range map[string]struct {
		make        func(*testing.T, *platform, chat.Options) chat.Sender
		token, send string
		tokens      []reply
		stale, sent reply
	}{
		"wecom": {wecom, wecomToken, wecomSend, ok(`{"access_token":"T1","expires_in":7200}`, `{"access_token":"T2","expires_in":7200}`),
			reply{200, `{"errcode":42001}`}, reply{200, `{"errcode":0,"msgid":"M"}`}},
		"dingtalk": {dingtalk, dingToken, dingSend, ok(`{"accessToken":"T1","expireIn":7200}`, `{"accessToken":"T2","expireIn":7200}`),
			reply{401, `{"code":"InvalidAuthentication"}`}, reply{200, `{"processQueryKey":"M"}`}},
		"feishu": {feishu, feishuToken, feishuSend, ok(`{"code":0,"access_token":"T1","expires_in":7200}`, `{"code":0,"access_token":"T2","expires_in":7200}`),
			reply{400, `{"code":99991663}`}, reply{200, `{"code":0,"data":{"message_id":"M"}}`}},
		"wechat": {wechat, wechatToken, wechatSend, ok(`{"access_token":"T1","expires_in":7200}`, `{"access_token":"T2","expires_in":7200}`),
			reply{200, `{"errcode":40001}`}, reply{200, `{"errcode":0,"msgid":"M"}`}},
	} {
		if name == "wechat" {
			c.sent.body = `{"errcode":0,"msgid":1}`
		}
		p := fake(t, map[string][]reply{c.token: c.tokens, c.send: {c.stale, c.sent, c.stale}})
		s := c.make(t, p, chat.Options{})
		if id, err := s.Send(t.Context(), m); err != nil || id == "" || len(p.calls(c.token)) != 2 {
			t.Errorf("%s: %q %v, %d tokens", name, id, err, len(p.calls(c.token)))
		}
		if _, err := s.Send(t.Context(), m); err == nil || errors.Is(err, chat.ErrRefused) || len(p.calls(c.send)) != 4 {
			t.Errorf("%s: refused twice: %v, %d sends", name, err, len(p.calls(c.send)))
		}
	}
}

// TestCredentialsRefused checks that wrong credentials end the message, say
// nothing of the secret, and are not tried again for a while.
func TestCredentialsRefused(t *testing.T) {
	m := notifications.ChatMessage{ID: "d", To: "u", Text: "x", Template: "T"}
	for name, c := range map[string]struct {
		make  func(*testing.T, *platform, chat.Options) chat.Sender
		token string
		reply reply
	}{
		"wecom":    {wecom, wecomToken, reply{200, `{"errcode":40001,"errmsg":"invalid credential"}`}},
		"dingtalk": {dingtalk, dingToken, reply{401, `{"code":"InvalidAuthentication","message":"no"}`}},
		"feishu":   {feishu, feishuToken, reply{400, `{"code":20002,"error":"invalid_client","error_description":"wrong secret"}`}},
		"wechat":   {wechat, wechatToken, reply{200, `{"errcode":40125,"errmsg":"invalid appsecret"}`}},
	} {
		p := fake(t, map[string][]reply{c.token: {c.reply}})
		now := clock()
		s := c.make(t, p, chat.Options{Now: func() time.Time { return now }})
		for range 3 {
			if _, err := s.Send(t.Context(), m); !errors.Is(err, chat.ErrRefused) || strings.Contains(err.Error(), appSecret) {
				t.Errorf("%s: %v", name, err)
			}
		}
		if n := len(p.calls(c.token)); n != 1 {
			t.Errorf("%s: asked %d times within a minute", name, n)
		}
		now = now.Add(time.Minute)
		if _, err := s.Send(t.Context(), m); err == nil || len(p.calls(c.token)) != 2 {
			t.Errorf("%s: not asked again: %v", name, err)
		}
	}
}

// TestTokenShared checks that sends at once share one request for a token,
// that one that gives up does not end it for the others, and that the token
// is asked for again before it expires.
func TestTokenShared(t *testing.T) {
	var tokens, sends atomic.Int64
	gate := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == wecomToken {
			<-gate
			_, _ = io.WriteString(w, `{"access_token":"T`+strconv.FormatInt(tokens.Add(1), 10)+`","expires_in":7200}`)
			return
		}
		sends.Add(1)
		_, _ = io.WriteString(w, `{"errcode":0,"msgid":"M"}`)
	}))
	defer srv.Close()
	var now atomic.Int64
	now.Store(clock().Unix())
	s, err := chat.NewWeCom(chat.WeComConfig{CorpID: "c", AgentID: 1, Secret: "s", Endpoint: srv.URL}, chat.Options{Now: func() time.Time { return time.Unix(now.Load(), 0) }})
	if err != nil {
		t.Fatal(err)
	}
	quit, cancel := context.WithCancel(t.Context())
	first := make(chan error)
	go func() { _, err := s.Send(quit, notifications.ChatMessage{To: "u", Text: "x"}); first <- err }()
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if _, err := s.Send(t.Context(), notifications.ChatMessage{To: "u", Text: "x"}); err != nil {
				t.Error(err)
			}
		})
	}
	cancel()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Errorf("canceled: %v", err)
	}
	close(gate)
	wg.Wait()
	if tokens.Load() != 1 || sends.Load() != 20 {
		t.Errorf("%d tokens, %d sends", tokens.Load(), sends.Load())
	}
	now.Add(7200 - 301)
	if _, err := s.Send(t.Context(), notifications.ChatMessage{To: "u", Text: "x"}); err != nil || tokens.Load() != 1 {
		t.Errorf("renewed too early: %v", err)
	}
	now.Add(2)
	if _, err := s.Send(t.Context(), notifications.ChatMessage{To: "u", Text: "x"}); err != nil || tokens.Load() != 2 {
		t.Errorf("not renewed before it expires: %v", err)
	}
}

// counter is a pacer that allows its limit and no more.
type counter struct {
	limit int
	taken map[string]int
}

func (c *counter) Allow(_ context.Context, key string) bool {
	if strings.Contains(key, robotKeyInURL) {
		panic("a robot's key in the counters")
	}
	c.taken[key]++
	return c.taken[key] <= c.limit
}

func TestPacing(t *testing.T) {
	limits := map[string]int{}
	o := chat.Options{Pacer: func(name string, limit int, _ time.Duration) (chat.Pacer, error) {
		limits[name] = limit
		return &counter{limit: limit, taken: map[string]int{}}, nil
	}}
	answer := `{"errcode":0,"code":0}`
	p := fake(t, map[string][]reply{robotPath: ok(answer)})
	for name, c := range map[string]struct {
		s    chat.Sender
		most int
	}{"wecom": {wecom(t, p, o), 20}, "dingtalk": {dingtalk(t, p, o), 20}, "feishu": {feishu(t, p, o), 5}} {
		var err error
		sent := 0
		for ; err == nil && sent < 200; sent++ {
			_, err = c.s.Send(t.Context(), notifications.ChatMessage{Group: "ops", Text: "x"})
		}
		if sent != c.most+1 || errors.Is(err, chat.ErrRefused) {
			t.Errorf("%s: %d sent before %v", name, sent-1, err)
		}
	}
	for name, n := range map[string]int{
		"wecom.robot.1m0s": 20, "wecom.person.1m0s": 30, "wecom.person.1h0m0s": 1000, "dingtalk.robot.1m0s": 20,
		"feishu.robot.1s": 5, "feishu.robot.1m0s": 100, "feishu.person.1s": 5,
	} {
		if limits[name] != n {
			t.Errorf("%s = %d, want %d", name, limits[name], n)
		}
	}
	bad := errors.New("no store")
	o.Pacer = func(string, int, time.Duration) (chat.Pacer, error) { return nil, bad }
	if _, err := chat.NewWeCom(chat.WeComConfig{Groups: groups(p, "")}, o); !errors.Is(err, bad) {
		t.Errorf("pacer: %v", err)
	}
}

// TestSecretsStayOut checks that errors of the network, which name the URL,
// do not leak its keys, and that a redirect is not followed with them.
func TestSecretsStayOut(t *testing.T) {
	var followed atomic.Bool
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { followed.Store(true) }))
	defer other.Close()
	moved := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	defer moved.Close()
	gone := httptest.NewServer(nil)
	gone.Close()
	for _, url := range []string{gone.URL, moved.URL} {
		p := &platform{Server: &httptest.Server{URL: url}}
		for _, s := range []chat.Sender{wecom(t, p, chat.Options{}), dingtalk(t, p, chat.Options{}), feishu(t, p, chat.Options{}), wechat(t, p, chat.Options{})} {
			for _, m := range []notifications.ChatMessage{{To: "u", Text: "x", Template: "T"}, {Group: "ops", Text: "x", To: "u", Template: "T"}} {
				_, err := s.Send(t.Context(), m)
				if err == nil || errors.Is(err, chat.ErrRefused) {
					t.Errorf("%T: %v", s, err)
				}
				if err != nil && (strings.Contains(err.Error(), appSecret) || strings.Contains(err.Error(), robotKeyInURL)) {
					t.Errorf("%T: a secret in %v", s, err)
				}
			}
		}
	}
	if followed.Load() {
		t.Error("followed a redirect")
	}
}

func TestValidate(t *testing.T) {
	robot := map[string]chat.Robot{"ops": {URL: "https://example.com/hook"}}
	signed := map[string]chat.Robot{"ops": {URL: "https://example.com/hook", Secret: "s"}}
	for name, c := range map[string]struct {
		config interface{ Validate() error }
		ok     bool
	}{
		"wecom people":          {chat.WeComConfig{CorpID: "c", AgentID: 1, Secret: "s"}, true},
		"wecom groups":          {chat.WeComConfig{Groups: robot}, true},
		"wecom nothing":         {chat.WeComConfig{}, false},
		"wecom half":            {chat.WeComConfig{CorpID: "c", Groups: robot}, false},
		"wecom signed":          {chat.WeComConfig{Groups: signed}, false},
		"wecom endpoint":        {chat.WeComConfig{CorpID: "c", AgentID: 1, Secret: "s", Endpoint: "http://example.com"}, false},
		"dingtalk people":       {chat.DingTalkConfig{ClientID: "c", ClientSecret: "s", RobotCode: "r"}, true},
		"dingtalk groups":       {chat.DingTalkConfig{Groups: signed}, true},
		"dingtalk half":         {chat.DingTalkConfig{ClientID: "c"}, false},
		"dingtalk nothing":      {chat.DingTalkConfig{}, false},
		"feishu people":         {chat.FeishuConfig{AppID: "c", AppSecret: "s"}, true},
		"feishu lark":           {chat.FeishuConfig{AppID: "c", AppSecret: "s", Endpoint: "https://open.larksuite.com", AccountsEndpoint: "https://accounts.larksuite.com"}, true},
		"feishu half a lark":    {chat.FeishuConfig{AppID: "c", AppSecret: "s", Endpoint: "https://open.larksuite.com"}, false},
		"feishu half":           {chat.FeishuConfig{AppSecret: "s"}, false},
		"feishu nothing":        {chat.FeishuConfig{}, false},
		"feishu robot name":     {chat.FeishuConfig{Groups: map[string]chat.Robot{"Ops Team": {URL: "https://example.com"}}}, false},
		"feishu robot no url":   {chat.FeishuConfig{Groups: map[string]chat.Robot{"ops": {}}}, false},
		"feishu robot http url": {chat.FeishuConfig{Groups: map[string]chat.Robot{"ops": {URL: "http://example.com/" + robotKeyInURL}}}, false},
		"wechat":                {chat.WeChatConfig{AppID: "a", AppSecret: "s"}, true},
		"wechat half":           {chat.WeChatConfig{AppID: "a"}, false},
	} {
		err := c.config.Validate()
		if (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
		if err != nil && strings.Contains(err.Error(), robotKeyInURL) {
			t.Errorf("%s: a key in %v", name, err)
		}
	}
	// Without an app, or a robot of the name, nothing can be sent.
	w := sender[*chat.WeCom](t)(chat.NewWeCom(chat.WeComConfig{Groups: robot}, chat.Options{}))
	d := sender[*chat.DingTalk](t)(chat.NewDingTalk(chat.DingTalkConfig{Groups: robot}, chat.Options{}))
	f := sender[*chat.Feishu](t)(chat.NewFeishu(chat.FeishuConfig{Groups: robot}, chat.Options{}))
	for _, s := range []chat.Sender{w, d, f} {
		for _, m := range []notifications.ChatMessage{{To: "u", Text: "x"}, {Group: "gone", Text: "x"}} {
			if _, err := s.Send(t.Context(), m); !errors.Is(err, chat.ErrRefused) {
				t.Errorf("%T %+v: %v", s, m, err)
			}
		}
	}
	if _, err := chat.NewDingTalk(chat.DingTalkConfig{}, chat.Options{}); err == nil {
		t.Error("dingtalk without settings")
	}
	if _, err := chat.NewFeishu(chat.FeishuConfig{}, chat.Options{}); err == nil {
		t.Error("feishu without settings")
	}
	if _, err := chat.NewWeChat(chat.WeChatConfig{}, chat.Options{}); err == nil {
		t.Error("wechat without settings")
	}
}
