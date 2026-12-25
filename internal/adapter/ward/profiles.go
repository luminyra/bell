package ward

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/luminyra/ward/sdk/apps"
)

const (
	// refusalTTL is how long ward's word on a stored key is kept, and
	// refusalTimeout how long a page of the console waits for it.
	refusalTTL     = time.Minute
	refusalTimeout = 3 * time.Second
)

// Profiles asks ward over HTTP what its apps are called and what their keys
// are.
type Profiles struct {
	apps.Directory

	keysMu sync.Mutex
	keys   map[string]verdict // by app.
}

// verdict is what ward said of the key of an app.
type verdict struct {
	key     string
	refused bool
	at      time.Time
}

func (p *Profiles) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

// Names returns what ward calls the apps, by ID: their ID for those that it has
// no name of, or does not tell of.
func (p *Profiles) Names(ctx context.Context, apps ...string) map[string]string {
	out := make(map[string]string, len(apps))
	for id, a := range p.Profiles(ctx, apps...) {
		out[id] = a.Name
	}
	return out
}

// CheckKey reports whether key is one of the secret keys of app, and whether
// ward says that it only reads.
func (p *Profiles) CheckKey(ctx context.Context, app, key string) (ok, readOnly bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, 2*cmp.Or(p.Timeout, 5*time.Second))
	defer cancel()
	ok, err = p.Directory.CheckKey(ctx, app, key)
	if !ok || err != nil || !strings.HasPrefix(key, "rk_") {
		// Any other key is a full one: ward tells them apart by the prefix.
		return ok, false, err
	}
	readOnly, err = p.readsOnly(ctx, key)
	return err == nil, readOnly, err
}

// Refuses reports whether ward takes key no longer for one of app's. It asks
// once a minute, and is false when ward does not say.
func (p *Profiles) Refuses(ctx context.Context, app, key string) bool {
	p.keysMu.Lock()
	v, ok := p.keys[app]
	p.keysMu.Unlock()
	if ok && v.key == key && p.now().Sub(v.at) < refusalTTL {
		return v.refused
	}
	ctx, cancel := context.WithTimeout(ctx, refusalTimeout)
	defer cancel()
	taken, _, err := p.CheckKey(ctx, app, key)
	if ctx.Err() != nil && errors.Is(context.Cause(ctx), context.Canceled) {
		return false // whoever asked has gone, which says nothing of ward.
	}
	v = verdict{key: key, refused: err == nil && !taken, at: p.now()}
	p.keysMu.Lock()
	defer p.keysMu.Unlock()
	if p.keys == nil {
		p.keys = map[string]verdict{}
	}
	p.keys[app] = v
	return v.refused
}

// readsOnly asks ward what key is.
func (p *Profiles) readsOnly(ctx context.Context, key string) (bool, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(p.URL, "/")+"/v1/access/key", nil)
	if err != nil {
		return false, err
	}
	r.Header.Set("Authorization", "Bearer "+key)
	client := http.Client{}
	if p.Client != nil {
		client = *p.Client
	}
	// Where a redirect leads is not ward, and must not see the key.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(r)
	if err != nil {
		return false, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("ward did not say what the key is: HTTP %d", resp.StatusCode)
	}
	var is struct{ ReadOnly bool }
	err = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&is)
	return is.ReadOnly, err
}
