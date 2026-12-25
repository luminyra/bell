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

	wardsdk "github.com/luminyra/ward/sdk"
	"github.com/luminyra/ward/sdk/leavers"
)

const (
	// profileTTL is how long a name is kept, and profileRetry how long ward is
	// not asked again after it did not answer: the console asks at each page.
	profileTTL   = time.Minute
	profileRetry = 10 * time.Second
	// refusalTTL is how long ward's word on a stored key is kept, and
	// refusalTimeout how long a page of the console waits for it.
	refusalTTL     = time.Minute
	refusalTimeout = 3 * time.Second
)

// Profiles asks ward over HTTP what its apps are called.
type Profiles struct {
	// URL is where ward serves HTTP.
	URL string
	// Client is for a ward behind mutual TLS. Nil is http.DefaultClient.
	Client  *http.Client
	Timeout time.Duration
	// Now is the clock. Nil means time.Now.
	Now func() time.Time

	mu    sync.Mutex
	known map[string]profile
	down  time.Time // when ward may be asked again.

	keysMu sync.Mutex
	keys   map[string]verdict // by app.
}

// verdict is what ward said of the key of an app.
type verdict struct {
	key     string
	refused bool
	at      time.Time
}

type profile struct {
	name string // empty for an app that ward does not have.
	at   time.Time
}

func (p *Profiles) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

// Names returns what ward calls the apps, by ID. It leaves out those that ward
// does not have, and, when ward does not answer, those it had not named before.
func (p *Profiles) Names(ctx context.Context, apps ...string) map[string]string {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	var ask []string
	for _, id := range apps {
		if x, ok := p.known[id]; !ok || now.Sub(x.at) > profileTTL {
			ask = append(ask, id)
		}
	}
	if len(ask) > 0 && !now.Before(p.down) {
		if names, err := p.ask(ctx, ask); err != nil {
			p.down = now.Add(profileRetry)
		} else {
			if p.known == nil {
				p.known = map[string]profile{}
			}
			for _, id := range ask {
				p.known[id] = profile{name: names[id], at: now}
			}
		}
	}
	out := map[string]string{}
	for _, id := range apps {
		if name := p.known[id].name; name != "" {
			out[id] = name
		}
	}
	return out
}

// HasApp reports whether ward has an app.
func (p *Profiles) HasApp(ctx context.Context, app string) (bool, error) {
	names, err := p.ask(ctx, []string{app})
	_, ok := names[app]
	return ok, err
}

// CheckKey reports whether key is one of the secret keys of app, and whether
// ward says that it only reads.
func (p *Profiles) CheckKey(ctx context.Context, app, key string) (ok, readOnly bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, 2*cmp.Or(p.Timeout, 5*time.Second))
	defer cancel()
	err = leavers.Checker{Ward: p.URL, App: app, Key: key, Client: p.Client}.Confirm(ctx)
	if errors.Is(err, leavers.ErrKey) {
		return false, false, nil
	}
	if err != nil || !strings.HasPrefix(key, "rk_") {
		// Any other key is a full one: ward tells them apart by the prefix.
		return err == nil, false, err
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

// ask returns the names of those of apps that ward has. One without a name is
// called by its ID.
func (p *Profiles) ask(ctx context.Context, apps []string) (map[string]string, error) {
	ctx, cancel := context.WithTimeout(ctx, cmp.Or(p.Timeout, 5*time.Second))
	defer cancel()
	all, err := wardsdk.AppProfiles(ctx, p.Client, p.URL, apps...)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(all))
	for id, a := range all {
		out[id] = cmp.Or(a.Name, id)
	}
	return out, nil
}
