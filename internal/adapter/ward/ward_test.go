package ward_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/luminyra/bell/internal/adapter/ward"
	"github.com/luminyra/bell/internal/adapter/ward/wardtest"
	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/trans/rpc"
)

// keys are those of the apps: blog has none.
func keys(app string) (string, error) { return map[string]string{"shop": "sk_shop"}[app], nil }

// TestWeChatOpenID checks that a user's openid is the one that ward has for
// the account asked about, and that a user without one has none.
func TestWeChatOpenID(t *testing.T) {
	fake := wardtest.Start(t, map[string]string{"sk_shop": "shop"})
	fake.SetUser("shop", "alice", wardtest.User{OpenIDs: map[string]string{"wx-pay": "o-other", "wx-account": "o-alice"}})
	fake.SetUser("shop", "bob", wardtest.User{})
	c, err := ward.Dial(fake.Addr, true, rpc.ClientOptions{}, keys, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	for _, x := range []struct{ app, user, account, want string }{
		{"shop", "alice", "wx-account", "o-alice"},
		{"shop", "alice", "wx-unknown", ""},
		{"shop", "bob", "wx-account", ""},
		{"shop", "nobody", "wx-account", ""},
		{"blog", "alice", "wx-account", ""}, // no secret key
	} {
		if got, err := c.WeChatOpenID(t.Context(), x.app, x.user, x.account); err != nil || got != x.want {
			t.Errorf("%+v: %q %v", x, got, err)
		}
	}
	fake.Break(true)
	if _, err := c.WeChatOpenID(t.Context(), "shop", "alice", "wx-account"); !errors.Is(err, notifications.ErrUnanswered) {
		t.Errorf("an openid without ward: %v", err)
	}
}

// TestCredentialAdmins checks that those who may decide are the members with
// the role on every page, without the agents.
func TestCredentialAdmins(t *testing.T) {
	fake := wardtest.Start(t, map[string]string{"sk_shop": "shop"})
	fake.SetUser("shop", "bot", wardtest.User{Roles: []string{"agent"}})
	admin := []string{"builder", "credential_admin"}
	fake.SetOrganization("shop", "org", wardtest.Member{UserID: "ann", Roles: admin}, wardtest.Member{UserID: "bob", Roles: []string{"builder"}},
		wardtest.Member{UserID: "bot", Roles: admin}, wardtest.Member{UserID: "cat"}, wardtest.Member{UserID: "dan", Roles: admin})
	fake.SetOrganization("shop", "empty")
	for _, id := range []string{"ann", "bob", "cat", "dan"} {
		fake.SetUser("shop", id, wardtest.User{})
	}
	c, err := ward.Dial(fake.Addr, true, rpc.ClientOptions{}, keys, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	for _, x := range []struct {
		app, organization string
		want              []string
		known             bool
	}{
		{"shop", "org", []string{"ann", "dan"}, true},
		{"shop", "empty", nil, true},
		{"shop", "gone", nil, true},
		{"blog", "org", nil, false}, // no secret key
	} {
		if got, known, err := c.CredentialAdmins(t.Context(), x.app, x.organization); err != nil || known != x.known || !slices.Equal(got, x.want) {
			t.Errorf("%+v: %v %v %v", x, got, known, err)
		}
	}
	// Each of them alone, as before a delivery.
	for _, x := range []struct {
		app, organization, user string
		want                    bool
	}{
		{"shop", "org", "ann", true}, {"shop", "org", "bob", false}, {"shop", "org", "bot", false}, {"shop", "org", "cat", false}, {"shop", "org", "dan", true},
		{"shop", "empty", "ann", false}, {"shop", "gone", "ann", false}, {"shop", "org", "nobody", false},
		{"blog", "org", "bob", true}, // no secret key
	} {
		if got, err := c.ManagesCredentials(t.Context(), x.app, x.organization, x.user); err != nil || got != x.want {
			t.Errorf("%+v: %v %v", x, got, err)
		}
	}
	fake.Break(true)
	if _, _, err := c.CredentialAdmins(t.Context(), "shop", "org"); err == nil {
		t.Error("an answer without ward")
	}
	if _, err := c.ManagesCredentials(t.Context(), "shop", "org", "ann"); err == nil {
		t.Error("an answer about one without ward")
	}
}

// TestUnanswered tells a ward that does not answer from one that refuses.
func TestUnanswered(t *testing.T) {
	fake := wardtest.Start(t, map[string]string{"sk_shop": "shop"})
	fake.SetOrganization("shop", "org")
	fake.SetUser("shop", "ann", wardtest.User{})
	calls := func(key string) map[string]error {
		c, err := ward.Dial(fake.Addr, true, rpc.ClientOptions{}, func(string) (string, error) { return key, nil }, 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		_, contact := c.Contact(t.Context(), "shop", "ann")
		_, _, admins := c.CredentialAdmins(t.Context(), "shop", "org")
		_, manages := c.ManagesCredentials(t.Context(), "shop", "org", "ann")
		_, targets := c.PushTargets(t.Context(), "shop", "ann")
		return map[string]error{"contact": contact, "admins": admins, "manages": manages, "targets": targets}
	}
	for call, err := range calls("sk_shop") {
		if err != nil {
			t.Errorf("%s: %v", call, err)
		}
	}
	for call, err := range calls("sk_other") {
		if !errors.Is(err, notifications.ErrWardKey) || errors.Is(err, notifications.ErrUnanswered) {
			t.Errorf("%s with a wrong key: %v", call, err)
		}
	}
	fake.Revoke("sk_shop", true)
	for call, err := range calls("sk_shop") {
		if !errors.Is(err, notifications.ErrWardKey) {
			t.Errorf("%s with a revoked key: %v", call, err)
		}
	}
	fake.Break(true)
	for call, err := range calls("sk_shop") {
		if !errors.Is(err, notifications.ErrUnanswered) {
			t.Errorf("%s without ward: %v", call, err)
		}
	}
}

// TestDisabled checks that a disabled user holds no role, although ward still
// has theirs, and holds it again once they are enabled.
func TestDisabled(t *testing.T) {
	fake := wardtest.Start(t, map[string]string{"sk_shop": "shop"})
	c, err := ward.Dial(fake.Addr, true, rpc.ClientOptions{}, keys, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	fake.SetOrganization("shop", "org", wardtest.Member{UserID: "ann", Roles: []string{"credential_admin"}})
	for _, disabled := range []bool{false, true, false} {
		fake.SetUser("shop", "ann", wardtest.User{Roles: []string{"lark.admin"}, Disabled: disabled})
		holds, err := c.HoldsRole(t.Context(), "shop", "ann", []string{"lark.admin"})
		if err != nil || holds == disabled {
			t.Errorf("disabled %v: holds the role %v, %v", disabled, holds, err)
		}
		if manages, err := c.ManagesCredentials(t.Context(), "shop", "org", "ann"); err != nil || manages == disabled {
			t.Errorf("disabled %v: manages credentials %v, %v", disabled, manages, err)
		}
	}
	if holds, err := c.HoldsRole(t.Context(), "shop", "nobody", []string{"lark.admin"}); holds || err != nil {
		t.Errorf("nobody: %v %v", holds, err)
	}
}
