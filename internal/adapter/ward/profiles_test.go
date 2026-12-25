package ward_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/bell/internal/adapter/ward"
)

func TestProfiles(t *testing.T) {
	asked, down := 0, false
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		if r.URL.Path == "/oauth2/revoke" {
			if r.FormValue("client_secret") != "sk_mine" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = io.WriteString(w, `{"error":"invalid_client"}`)
			}
			return
		}
		asked++
		if len(r.URL.Query()["app_id"]) > 50 {
			t.Error("more than ward names at once")
		}
		_, _ = io.WriteString(w, `{"apps":[{"app_id":"shop","name":"Shop"},{"app_id":"plain","name":""}]}`)
	}))
	defer s.Close()
	now := time.Now()
	p := &ward.Profiles{URL: s.URL + "/", Now: func() time.Time { return now }}
	ctx := t.Context()
	for range 2 {
		if got := p.Names(ctx, "shop", "plain", "none"); len(got) != 2 || got["shop"] != "Shop" || got["plain"] != "plain" || asked != 1 {
			t.Errorf("%v, asked %d times", got, asked)
		}
	}
	many := make([]string, 60)
	for i := range many {
		many[i] = "app-" + strconv.Itoa(i)
	}
	if p.Names(ctx, many...); asked != 3 {
		t.Errorf("asked %d times", asked)
	}
	for app, want := range map[string]bool{"shop": true, "none": false} {
		if has, err := p.HasApp(ctx, app); has != want || err != nil {
			t.Errorf("%s: %v %v", app, has, err)
		}
	}
	for key, want := range map[string]bool{"sk_mine": true, "sk_other": false} {
		if ok, err := p.CheckKey(ctx, "shop", key); ok != want || err != nil {
			t.Errorf("%s: %v %v", key, ok, err)
		}
	}
	// Without ward, the names from before stay, and it is not asked each time.
	down = true
	now = now.Add(2 * time.Minute)
	if got := p.Names(ctx, "shop", "new"); len(got) != 1 || got["shop"] != "Shop" {
		t.Errorf("%v", got)
	}
	down = false
	if got := p.Names(ctx, "shop"); got["shop"] != "Shop" || asked != 5 {
		t.Errorf("%v, asked %d times", got, asked)
	}
	down = true
	if _, err := p.HasApp(ctx, "shop"); err == nil {
		t.Error("an app of a ward that is down")
	}
	if _, err := p.CheckKey(ctx, "shop", "sk_mine"); err == nil || strings.Contains(err.Error(), "sk_mine") {
		t.Error(err)
	}
}
