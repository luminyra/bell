package ward_test

import (
	"testing"
	"time"

	"github.com/luminyra/bell/internal/adapter/ward"
	"github.com/luminyra/bell/internal/adapter/ward/wardtest"
	"github.com/luminyra/trans/rpc"
	wardsdk "github.com/luminyra/ward/sdk"
)

// TestWeChatOpenID checks that a user's openid is the one that ward has for
// the account asked about, and that a user without one has none.
func TestWeChatOpenID(t *testing.T) {
	fake := wardtest.Start(t, map[string]string{"sk_shop": "shop"})
	fake.SetUser("shop", "alice", wardtest.User{OpenIDs: map[string]string{"wx-pay": "o-other", "wx-account": "o-alice"}})
	fake.SetUser("shop", "bob", wardtest.User{})
	c, err := ward.Dial(wardsdk.ClientConfig{Address: fake.Addr, SecretKeys: map[string]string{"shop": "sk_shop"}, Insecure: true}, rpc.ClientOptions{}, 5*time.Second)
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
	if _, err := c.WeChatOpenID(t.Context(), "shop", "alice", "wx-account"); err == nil {
		t.Error("an openid without ward")
	}
}
