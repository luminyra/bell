package sms

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // The API's signature method is HMAC-SHA1.
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/veto"
)

// AliyunConfig configures Alibaba Cloud SMS (dysmsapi).
type AliyunConfig struct {
	AccessKeyID     string `toml:"access_key_id"`
	AccessKeySecret string `toml:"access_key_secret" secret:"true"`
	// SignName is the approved signature that starts each text.
	SignName string `toml:"sign_name"`
	// Endpoint is the API's URL. Empty is https://dysmsapi.aliyuncs.com/.
	Endpoint string `toml:"endpoint"`
	// RegionID is sent as RegionId. Empty is cn-hangzhou.
	RegionID string `toml:"region_id"`
}

// Validate reports a missing setting.
func (c AliyunConfig) Validate() error {
	if c.AccessKeyID == "" || c.AccessKeySecret == "" || c.SignName == "" {
		return errors.New("aliyun needs access_key_id, access_key_secret and sign_name")
	}
	return validEndpoint(c.Endpoint)
}

// Aliyun sends texts through Alibaba Cloud's SendSms, signed with the RPC
// signature, version 1.0.
type Aliyun struct {
	Config AliyunConfig
	Client *http.Client
	// Now and Nonce make a request reproducible in tests. Nil means the
	// clock and a random nonce.
	Now   func() time.Time
	Nonce func() string
}

// Send sends m, whose Template is a template code such as SMS_123456789. The
// ID returned is the BizId.
func (a *Aliyun) Send(ctx context.Context, m notifications.SMSMessage) (string, error) {
	if m.Template == "" {
		return "", refused("aliyun", "NoTemplate", "an Alibaba Cloud text needs a template code")
	}
	params := map[string]string{}
	for _, p := range m.Params {
		params[p.Name] = p.Value
	}
	templateParam, err := json.Marshal(params)
	if err != nil {
		return "", err
	}
	status, raw, err := a.call(ctx, map[string]string{
		"Action":        "SendSms",
		"PhoneNumbers":  aliyunNumber(m.To),
		"SignName":      a.Config.SignName,
		"TemplateCode":  m.Template,
		"TemplateParam": string(templateParam),
	})
	if err != nil {
		return "", err
	}
	var resp struct {
		Code    string `json:"Code"`
		Message string `json:"Message"`
		BizID   string `json:"BizId"`
	}
	if jsonErr := json.Unmarshal(raw, &resp); jsonErr != nil || resp.Code == "" {
		if retryable(status) || status < 400 {
			return "", statusError("aliyun", status, raw)
		}
		return "", refused("aliyun", http.StatusText(status), strings.TrimSpace(string(raw)))
	}
	switch {
	case resp.Code == "OK":
		return resp.BizID, nil
	case strings.HasPrefix(resp.Code, "isp.") || strings.Contains(resp.Code, "Throttling") ||
		resp.Code == "isv.BUSINESS_LIMIT_CONTROL" || retryable(status):
		return "", statusError("aliyun", status, raw)
	}
	return "", refused("aliyun", resp.Code, resp.Message)
}

// call posts an RPC request of params, with the common parameters added
// and signed, and returns the status and body.
func (a *Aliyun) call(ctx context.Context, params map[string]string) (int, []byte, error) {
	now, nonce := time.Now, randomNonce
	if a.Now != nil {
		now = a.Now
	}
	if a.Nonce != nil {
		nonce = a.Nonce
	}
	query := map[string]string{
		"AccessKeyId":      a.Config.AccessKeyID,
		"Format":           "JSON",
		"RegionId":         cmp.Or(a.Config.RegionID, "cn-hangzhou"),
		"SignatureMethod":  "HMAC-SHA1",
		"SignatureNonce":   nonce(),
		"SignatureVersion": "1.0",
		"Timestamp":        now().UTC().Format("2006-01-02T15:04:05Z"),
		"Version":          "2017-05-25",
	}
	maps.Copy(query, params)
	signature, canonical := AliyunSign(http.MethodPost, query, a.Config.AccessKeySecret)
	body := canonical + "&Signature=" + aliyunEscape(signature)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cmp.Or(a.Config.Endpoint, "https://dysmsapi.aliyuncs.com/"), strings.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return do(a.Client, req)
}

// AliyunSign signs the parameters of an RPC request with secret, as Alibaba
// Cloud's signature version 1.0 describes, and returns the signature and the
// canonicalized query string it signed.
func AliyunSign(method string, params map[string]string, secret string) (signature, canonical string) {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	pairs := make([]string, len(keys))
	for i, k := range keys {
		pairs[i] = aliyunEscape(k) + "=" + aliyunEscape(params[k])
	}
	canonical = strings.Join(pairs, "&")
	toSign := method + "&" + aliyunEscape("/") + "&" + aliyunEscape(canonical)
	mac := hmac.New(sha1.New, []byte(secret+"&"))
	mac.Write([]byte(toSign))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil)), canonical
}

// aliyunEscape percent-encodes s as RFC 3986 does, which the signature
// needs: spaces as %20, and * and ~ as %2A and ~.
func aliyunEscape(s string) string {
	e := url.QueryEscape(s)
	e = strings.ReplaceAll(e, "+", "%20")
	e = strings.ReplaceAll(e, "*", "%2A")
	return strings.ReplaceAll(e, "%7E", "~")
}

// aliyunNumber writes an E.164 number as Alibaba Cloud takes it: without the
// plus, and without the country code for mainland China.
func aliyunNumber(to string) string {
	n := strings.TrimPrefix(to, "+")
	if strings.HasPrefix(to, "+86") {
		return strings.TrimPrefix(n, "86")
	}
	return n
}

func randomNonce() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func validEndpoint(endpoint string) error {
	if endpoint != "" && httpsURL(endpoint) != nil {
		return errors.New("endpoint must be an https URL")
	}
	return nil
}

// httpsURL accepts an https URL, or an http one of this machine: the providers
// take the account's credentials with each request.
var httpsURL = veto.HTTPS(veto.Loopback)
