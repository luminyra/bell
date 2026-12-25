package ward

import (
	"cmp"
	"context"
	"errors"
	"net/http"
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

// CheckKey reports whether key is one of the secret keys of app.
func (p *Profiles) CheckKey(ctx context.Context, app, key string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*cmp.Or(p.Timeout, 5*time.Second))
	defer cancel()
	err := leavers.Checker{Ward: p.URL, App: app, Key: key, Client: p.Client}.Confirm(ctx)
	if errors.Is(err, leavers.ErrKey) {
		return false, nil
	}
	return err == nil, err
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
