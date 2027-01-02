//go:build integration

package e2e

import (
	"bytes"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	adminv1 "github.com/luminyra/bell/api/gen/go/bell/admin/v1"
)

// toolResult is what a tool answers a model.
type toolResult struct {
	Text    string
	IsError bool
}

// mcp asks the console's MCP endpoint and decodes the result of the request
// into out.
func (e *env) mcp(token, method string, params, out any) int {
	e.t.Helper()
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if err != nil {
		e.t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(e.t.Context(), http.MethodPost, "http://"+e.addrs["http"].String()+"/console/mcp", bytes.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "claude-code/2.0")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode
	}
	answer := struct {
		Result any             `json:"result"`
		Error  json.RawMessage `json:"error"`
	}{Result: out}
	if err := json.NewDecoder(resp.Body).Decode(&answer); err != nil || answer.Error != nil {
		e.t.Fatalf("%s: %v %s", method, err, answer.Error)
	}
	return resp.StatusCode
}

// tool calls a tool of the console as the holder of token.
func (e *env) tool(token, name string, args any) toolResult {
	e.t.Helper()
	var r struct {
		Content []struct{ Text string }
		IsError bool
	}
	if code := e.mcp(token, "tools/call", map[string]any{"name": name, "arguments": args}, &r); code != http.StatusOK || len(r.Content) != 1 {
		e.t.Fatalf("%s: %d %+v", name, code, r)
	}
	return toolResult{r.Content[0].Text, r.IsError}
}

// TestConsoleMCP does with tools what an operator does in the console.
func TestConsoleMCP(t *testing.T) {
	e := start(t)
	for who, token := range map[string]string{"no one": "", "an app": key, "a user": e.token("root"), "nonsense": "x.y.z"} {
		if code := e.mcp(token, "tools/list", map[string]any{}, nil); code != http.StatusUnauthorized {
			t.Errorf("tools/list as %s: %d", who, code)
		}
	}
	admin, viewer, nobody := e.operator("root", "bell.admin"), e.operator("eve", "bell.viewer"), e.operator("mallory")
	var list struct {
		Tools []struct{ Name string }
	}
	if code := e.mcp(nobody, "tools/list", map[string]any{}, &list); code != http.StatusOK || len(list.Tools) != len(adminv1.AdminService_ServiceDesc.Methods) {
		t.Errorf("tools: %d %+v", code, list)
	}

	if r := e.tool(viewer, "get_app", map[string]any{"appId": "shop"}); r.IsError || !strings.Contains(r.Text, `"revision"`) {
		t.Errorf("read: %+v", r)
	}
	// Their own inbox is anyone's, and nothing else.
	if r := e.tool(nobody, "list_my_inbox", map[string]any{"unreadOnly": true}); r.IsError {
		t.Errorf("inbox: %+v", r)
	}
	for token, name := range map[string]string{nobody: "list_apps", viewer: "create_app_key"} {
		args := map[string]any{}
		if name == "create_app_key" {
			args = map[string]any{"appId": "shop", "name": "x"}
		}
		if r := e.tool(token, name, args); !r.IsError || !strings.Contains(r.Text, "BELL_FORBIDDEN") {
			t.Errorf("%s without the role: %+v", name, r)
		}
	}
	// What bell says of a mistake reaches the model.
	if r := e.tool(admin, "get_app", map[string]any{"appId": "nowhere"}); !r.IsError || !strings.Contains(r.Text, "BELL_UNKNOWN_APP") {
		t.Errorf("unknown app: %+v", r)
	}

	r := e.tool(admin, "create_app_key", map[string]any{"appId": "shop", "name": "made by an AI"})
	var made struct {
		Key    struct{ KeyID string }
		Secret string
	}
	if err := json.Unmarshal([]byte(r.Text), &made); err != nil || r.IsError || !strings.HasPrefix(made.Secret, "bk_") {
		t.Fatalf("create: %v, error %v", err, r.IsError)
	}
	if r := e.tool(admin, "revoke_app_key", map[string]any{"appId": "shop", "keyId": made.Key.KeyID}); r.IsError {
		t.Errorf("revoke: %+v", r)
	}
	if code := e.call(http.MethodPost, "/v1/admin/apps/shop/keys", admin, map[string]any{"name": "made by hand"}, &made); code != http.StatusOK {
		t.Fatalf("create by hand: %d", code)
	}
	rows, err := e.db.QueryContext(t.Context(), "SELECT action, actor_id, client_ip, user_agent FROM bell_audit WHERE action LIKE 'key.%' AND actor_id = 'root' ORDER BY recorded_at, id")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var log []string
	for rows.Next() {
		var action, actor, ip, agent string
		if err := rows.Scan(&action, &actor, &ip, &agent); err != nil {
			t.Fatal(err)
		}
		log = append(log, strings.Join([]string{action, actor, ip, agent}, "|"))
	}
	want := []string{"key.create|root|127.0.0.1|mcp claude-code/2.0", "key.revoke|root|127.0.0.1|mcp claude-code/2.0", "key.create|root|127.0.0.1|"}
	if err := rows.Err(); err != nil || !slices.Equal(log, want) {
		t.Errorf("audit log: %q, %v", log, err)
	}
	if strings.Contains(e.log.String(), made.Secret) {
		t.Error("the log has a key")
	}
}
