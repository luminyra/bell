package chat

import (
	"context"
	"errors"
	"sync"
	"time"
)

const (
	// tokenTimeout bounds a request for an access token, which outlives the
	// call that began it: others wait for the same one.
	tokenTimeout = 15 * time.Second
	// tokenPause is how long refused credentials are not tried again. WeCom
	// blocks an address that keeps asking with a wrong secret.
	tokenPause = time.Minute
	// tokenMargin is the most a token is renewed before it expires.
	tokenMargin = 5 * time.Minute
)

// tokens keeps an app's access token until shortly before it expires. Calls
// that find none share one request for it.
type tokens struct {
	fetch func(ctx context.Context) (token string, ttl time.Duration, err error)
	now   func() time.Time

	mu      sync.Mutex
	token   string
	expires time.Time
	refusal error // of the credentials, until retry
	retry   time.Time
	call    *tokenCall
}

type tokenCall struct {
	done  chan struct{}
	token string
	err   error
}

// get returns the token, asking for one when there is none.
func (t *tokens) get(ctx context.Context) (string, error) {
	t.mu.Lock()
	now := t.now()
	if t.token != "" && now.Before(t.expires) {
		defer t.mu.Unlock()
		return t.token, nil
	}
	if t.refusal != nil && now.Before(t.retry) {
		defer t.mu.Unlock()
		return "", t.refusal
	}
	c := t.call
	if c == nil {
		c = &tokenCall{done: make(chan struct{})}
		t.call = c
		go t.run(context.WithoutCancel(ctx), c)
	}
	t.mu.Unlock()
	select {
	case <-c.done:
		return c.token, c.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (t *tokens) run(ctx context.Context, c *tokenCall) {
	ctx, cancel := context.WithTimeout(ctx, tokenTimeout)
	defer cancel()
	token, ttl, err := t.fetch(ctx)
	t.mu.Lock()
	defer t.mu.Unlock()
	c.token, c.err, t.call = token, err, nil
	t.refusal = nil
	switch now := t.now(); {
	case err == nil:
		t.token, t.expires = token, now.Add(ttl-min(ttl/10, tokenMargin))
	case errors.Is(err, ErrRefused):
		t.refusal, t.retry = err, now.Add(tokenPause)
	}
	close(c.done)
}

// drop forgets token, which the platform no longer takes, unless a newer one
// has replaced it.
func (t *tokens) drop(token string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.token == token {
		t.token = ""
	}
}

// errStale marks the refusal of an access token. Platforms may end one
// early, as when another process asks for a new one.
var errStale = errors.New("the access token was not taken")

// use calls send with the token, and once more with a new one when the
// platform does not take it.
func (t *tokens) use(ctx context.Context, send func(token string) (string, error)) (string, error) {
	token, err := t.get(ctx)
	if err != nil {
		return "", err
	}
	id, err := send(token)
	if !errors.Is(err, errStale) {
		return id, err
	}
	t.drop(token)
	if token, err = t.get(ctx); err != nil {
		return "", err
	}
	id, err = send(token)
	if errors.Is(err, errStale) {
		t.drop(token)
	}
	return id, err
}
