package ward

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/luminyra/ward/sdk/go/apps"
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
	return p.Directory.KeyAccess(ctx, app, key)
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
