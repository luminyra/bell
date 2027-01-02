package mcp

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/luminyra/dock/httptools/httptoolstest"
)

// TestEveryMethodHasATool fails for a new method until service says what it
// is as a tool, or why it is none.
func TestEveryMethodHasATool(t *testing.T) {
	s := service()
	tools, err := s.Tools()
	if err != nil {
		t.Fatal(err)
	}
	httptoolstest.Complete(t, s.Routes(), tools, s.Excluded())
	if _, err := New(http.NotFoundHandler(), func(next http.Handler) http.Handler { return next }, "test", slog.Default()); err != nil {
		t.Error(err)
	}
}

// TestChannelSettings keeps the names that save_channel lists those of the
// providers.
func TestChannelSettings(t *testing.T) {
	data, err := os.ReadFile("../../adapter/providers/testdata/channel-settings.json")
	if err != nil {
		t.Fatal(err)
	}
	var forms map[string]struct {
		Settings []struct {
			Name   string
			Secret bool
		}
	}
	if err := json.Unmarshal(data, &forms); err != nil || len(forms) == 0 {
		t.Fatal(err)
	}
	for channel, form := range forms {
		_, names, ok := strings.Cut(channelSettings, "\n"+strings.ToLower(strings.TrimPrefix(channel, "CHANNEL_")))
		names, _, _ = strings.Cut(names, "\n")
		for _, s := range form.Settings {
			if strings.HasPrefix(s.Name, "apns_sandbox.") || channel == "CHANNEL_WECOM" && s.Name == "groups.*.secret" {
				continue // as apns has them; and a wecom robot has no secret
			}
			name := strings.Replace(s.Name, "*", "<name>", 1)
			if s.Secret {
				name += "*"
			}
			if !strings.Contains(names, " "+name) {
				t.Errorf("%s: %s is not listed", channel, name)
			}
		}
		if !ok {
			t.Errorf("%s is not listed", channel)
		}
	}
}
