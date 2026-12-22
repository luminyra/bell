package sms

import (
	"bytes"
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/luminyra/bell/internal/application/notifications"
)

// TencentConfig configures Tencent Cloud SMS.
type TencentConfig struct {
	SecretID  string `toml:"secret_id"`
	SecretKey string `toml:"secret_key" secret:"true"`
	// SDKAppID is the SMS application's SdkAppId, such as 1400006666.
	SDKAppID string `toml:"sdk_app_id"`
	// SignName is the approved signature; required for mainland China.
	SignName string `toml:"sign_name"`
	// Region is sent as X-TC-Region. Empty is ap-guangzhou.
	Region string `toml:"region"`
	// Endpoint is the API's URL. Empty is https://sms.tencentcloudapi.com/.
	Endpoint string `toml:"endpoint"`
}

// Validate reports a missing setting.
func (c TencentConfig) Validate() error {
	if c.SecretID == "" || c.SecretKey == "" || c.SDKAppID == "" {
		return errors.New("tencent needs secret_id, secret_key and sdk_app_id")
	}
	return validEndpoint(c.Endpoint)
}

// Tencent sends texts through Tencent Cloud's SendSms, version 2021-01-11,
// signed with TC3-HMAC-SHA256.
type Tencent struct {
	Config TencentConfig
	Client *http.Client
	// Now makes a request reproducible in tests. Nil means the clock.
	Now func() time.Time
}

// Send sends m, whose Template is a template ID. The ID returned is the
// SerialNo.
func (t *Tencent) Send(ctx context.Context, m notifications.SMSMessage) (string, error) {
	if m.Template == "" {
		return "", refused("tencent", "NoTemplate", "a Tencent Cloud text needs a template ID")
	}
	values := make([]string, len(m.Params))
	for i, p := range m.Params {
		values[i] = p.Value
	}
	payload, err := json.Marshal(map[string]any{
		"PhoneNumberSet": []string{m.To}, "SmsSdkAppId": t.Config.SDKAppID, "SignName": t.Config.SignName,
		"TemplateId": m.Template, "TemplateParamSet": values,
	})
	if err != nil {
		return "", err
	}
	status, raw, err := t.call(ctx, "SendSms", payload)
	if err != nil {
		return "", err
	}
	var resp struct {
		Response struct {
			Error *struct {
				Code    string `json:"Code"`
				Message string `json:"Message"`
			} `json:"Error"`
			SendStatusSet []struct {
				SerialNo string `json:"SerialNo"`
				Code     string `json:"Code"`
				Message  string `json:"Message"`
			} `json:"SendStatusSet"`
		} `json:"Response"`
	}
	if jsonErr := json.Unmarshal(raw, &resp); jsonErr != nil || retryable(status) {
		return "", statusError("tencent", status, raw)
	}
	if e := resp.Response.Error; e != nil {
		if tencentRetryable(e.Code) {
			return "", statusError("tencent", status, raw)
		}
		return "", refused("tencent", e.Code, e.Message)
	}
	if len(resp.Response.SendStatusSet) != 1 {
		return "", statusError("tencent", status, raw)
	}
	s := resp.Response.SendStatusSet[0]
	switch {
	case s.Code == "Ok":
		return s.SerialNo, nil
	case tencentRetryable(s.Code):
		return "", statusError("tencent", status, raw)
	}
	return "", refused("tencent", s.Code, s.Message)
}

// call posts payload as action, signed, and returns the status and body.
func (t *Tencent) call(ctx context.Context, action string, payload []byte) (int, []byte, error) {
	endpoint := cmp.Or(t.Config.Endpoint, "https://sms.tencentcloudapi.com/")
	u, err := url.Parse(endpoint)
	if err != nil {
		return 0, nil, err
	}
	now := time.Now
	if t.Now != nil {
		now = t.Now
	}
	const contentType = "application/json; charset=utf-8"
	stamp := now().Unix()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Authorization", TencentAuthorization(t.Config.SecretID, t.Config.SecretKey, "sms", u.Host, action, contentType, payload, stamp))
	req.Header.Set("X-TC-Action", action)
	req.Header.Set("X-TC-Version", "2021-01-11")
	req.Header.Set("X-TC-Timestamp", strconv.FormatInt(stamp, 10))
	req.Header.Set("X-TC-Region", cmp.Or(t.Config.Region, "ap-guangzhou"))
	return do(t.Client, req)
}

func tencentRetryable(code string) bool {
	return strings.HasPrefix(code, "InternalError") || strings.HasPrefix(code, "RequestLimitExceeded") ||
		strings.HasPrefix(code, "ResourceUnavailable")
}

// TencentAuthorization returns the Authorization header of a POST of action
// to host with payload, made at stamp in Unix seconds, signed with
// TC3-HMAC-SHA256 over the content-type, host and x-tc-action headers, as
// Tencent Cloud API 3.0 describes.
func TencentAuthorization(secretID, secretKey, service, host, action, contentType string, payload []byte, stamp int64) string {
	date := time.Unix(stamp, 0).UTC().Format("2006-01-02")
	scope := date + "/" + service + "/tc3_request"
	toSign := "TC3-HMAC-SHA256\n" + strconv.FormatInt(stamp, 10) + "\n" + scope + "\n" +
		sha256Hex([]byte(tencentCanonical(host, action, contentType, payload)))
	key := hmacSHA256([]byte("TC3"+secretKey), date)
	key = hmacSHA256(key, service)
	key = hmacSHA256(key, "tc3_request")
	signature := hex.EncodeToString(hmacSHA256(key, toSign))
	return "TC3-HMAC-SHA256 Credential=" + secretID + "/" + scope + ", SignedHeaders=" + tencentSignedHeaders + ", Signature=" + signature
}

const tencentSignedHeaders = "content-type;host;x-tc-action"

// tencentCanonical is the canonical request that TC3-HMAC-SHA256 signs.
func tencentCanonical(host, action, contentType string, payload []byte) string {
	return "POST\n/\n\n" +
		"content-type:" + contentType + "\nhost:" + host + "\nx-tc-action:" + strings.ToLower(action) + "\n\n" +
		tencentSignedHeaders + "\n" + sha256Hex(payload)
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func hmacSHA256(key []byte, msg string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(msg))
	return mac.Sum(nil)
}
