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
		if got := p.Names(ctx, "shop", "plain", "none"); len(got) != 3 || got["shop"] != "Shop" || got["plain"] != "plain" || got["none"] != "none" || asked != 1 {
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
		if has, err := p.Has(ctx, app); has != want || err != nil {
			t.Errorf("%s: %v %v", app, has, err)
		}
	}
	for key, want := range map[string]bool{"sk_mine": true, "sk_other": false} {
		if ok, readOnly, err := p.CheckKey(ctx, "shop", key); ok != want || readOnly || err != nil {
			t.Errorf("%s: %v %v %v", key, ok, readOnly, err)
		}
	}
	// Without ward, the names from before stay, and it is not asked each time.
	down = true
	now = now.Add(2 * time.Minute)
	if got := p.Names(ctx, "shop", "new"); len(got) != 2 || got["shop"] != "Shop" || got["new"] != "new" {
		t.Errorf("%v", got)
	}
	down = false
	if got := p.Names(ctx, "shop"); got["shop"] != "Shop" || asked != 5 {
		t.Errorf("%v, asked %d times", got, asked)
	}
	down = true
	if _, err := p.Has(ctx, "shop"); err == nil {
		t.Error("an app of a ward that is down")
	}
	if _, _, err := p.CheckKey(ctx, "shop", "sk_mine"); err == nil || strings.Contains(err.Error(), "sk_mine") {
		t.Error(err)
	}
}

// Ward says what a key is, whatever it begins with.
func TestCheckKeyThatOnlyReads(t *testing.T) {
	answer, code, calls := "", http.StatusOK, 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/v1/access/key" || r.Header.Get("Authorization") != "Bearer rk_mine" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(code)
		_, _ = io.WriteString(w, answer)
	}))
	defer s.Close()
	p := &ward.Profiles{URL: s.URL}
	for _, x := range []struct {
		answer       string
		code         int
		ok, readOnly bool
		fails        bool
	}{
		{`{"appId":"shop","readOnly":true}`, 200, true, true, false},
		{`{"appId":"shop","readOnly":false}`, 200, true, false, false},
		{`{"appId":"blog","readOnly":true}`, 200, false, false, false},
		{`{}`, 401, false, false, false},
		{`{}`, 404, false, false, true}, // a ward without such keys.
	} {
		answer, code, calls = x.answer, x.code, 0
		if ok, readOnly, err := p.CheckKey(t.Context(), "shop", "rk_mine"); ok != x.ok || readOnly != x.readOnly || (err != nil) != x.fails {
			t.Errorf("%s: %v %v %v", x.answer, ok, readOnly, err)
		}
		if calls != 1 {
			t.Errorf("asked ward %d times, want 1", calls)
		}
	}
}

// Ward is asked once a minute whether it still takes a key, and only its word
// counts against one.
func TestRefuses(t *testing.T) {
	asked, code := 0, http.StatusOK
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked++
		w.WriteHeader(code)
		_, _ = io.WriteString(w, `{"appId":"shop","readOnly":true}`)
	}))
	defer s.Close()
	now := time.Now()
	p := &ward.Profiles{URL: s.URL, Now: func() time.Time { return now }}
	for _, x := range []struct {
		code int
		want bool
	}{{http.StatusOK, false}, {http.StatusUnauthorized, true}, {http.StatusBadGateway, false}, {http.StatusUnauthorized, true}} {
		code = x.code
		now = now.Add(2 * time.Minute)
		before := asked
		if got := p.Refuses(t.Context(), "shop", "rk_mine"); got != x.want {
			t.Errorf("%d: refused %v", x.code, got)
		}
		first := asked
		if got := p.Refuses(t.Context(), "shop", "rk_mine"); got != x.want || asked != first || first == before {
			t.Errorf("%d again: refused %v, asked %d times", x.code, got, asked-before)
		}
	}
	code = http.StatusOK
	if p.Refuses(t.Context(), "shop", "rk_next") {
		t.Error("another key is judged by the one before")
	}
}
