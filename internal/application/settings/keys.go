package settings

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"unicode/utf8"
	"uuid"

	"github.com/luminyra/bell/internal/application/audit"
	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/conf/stored"
	"github.com/luminyra/seal"
	"github.com/luminyra/wake"
)

// KeyPrefix starts every key of an app's backends.
const KeyPrefix = "bk"

// Digest returns what is kept of a key: its SHA-256, in hex. A key is random
// and long, so that nobody finds it from that.
func Digest(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// CreateKey makes a key for the backends of an app. The key itself is in the
// answer, and nowhere after.
type CreateKey struct {
	App  string
	Name string
	// Admin lets the key edit the app's templates too.
	Admin bool
}

// NewKey is a key that was just made.
type NewKey struct {
	Key
	Secret string
}

// Validate checks the name.
func (c CreateKey) Validate() error { return keyName(c.Name) }

func keyName(name string) error {
	if strings.TrimSpace(name) == "" || utf8.RuneCountInString(name) > 64 || strings.ContainsFunc(name, func(r rune) bool { return r < ' ' }) {
		return notify.Invalid("name", "Give the key a name of up to 64 characters, such as what uses it.")
	}
	return nil
}

type createKey struct{ s *Service }

func (h createKey) Handle(ctx context.Context, c CreateKey) (NewKey, error) {
	if _, err := h.s.change(ctx, c.App); err != nil {
		return NewKey{}, err
	}
	secret, _, err := seal.GenerateAPIKey(KeyPrefix)
	if err != nil {
		return NewKey{}, err
	}
	k, err := h.s.AddKey(ctx, c.App, strings.TrimSpace(c.Name), secret, c.Admin)
	return NewKey{Key: k, Secret: secret}, err
}

// AddKey stores what is kept of a key, in the transaction of ctx.
func (s *Service) AddKey(ctx context.Context, app, name, secret string, admin bool) (Key, error) {
	if app == s.ConsoleApp {
		return Key{}, notify.Invalid("app_id", "Operators sign in to this app. Only the platform's own services tell them something through bell, by their events, so it has no keys.")
	}
	keys, err := s.Store.Keys(ctx, app)
	if err != nil {
		return Key{}, err
	}
	if len(keys) >= MaxKeys {
		return Key{}, notify.Invalid("name", "The app has 20 keys already. Revoke one that is no longer used.")
	}
	k := Key{
		ID: uuid.NewV7().String(), App: app, Name: name, Digest: Digest(secret), Hint: stored.Hint(secret), Admin: admin,
		CreateTime: s.now(), CreatedBy: author(ctx),
	}
	if err := s.Store.AddKey(ctx, k); err != nil {
		return Key{}, err
	}
	return k, audit.Record(ctx, s.Audit, app, audit.CreateKey, audit.Key, k.ID, map[string]any{"name": k.Name, "admin": k.Admin})
}

// author returns who makes the change of ctx.
func author(ctx context.Context) string { return wake.OriginFrom(ctx).Actor.ID }

// CreateKey makes a key.
func (s *Service) CreateKey(ctx context.Context, c CreateKey) (NewKey, error) {
	return changed(ctx, s, s.useCases().createKey, c)
}

// RevokeKey deletes a key, with which nobody can call bell from then on.
type RevokeKey struct{ App, ID string }

type revokeKey struct{ s *Service }

func (h revokeKey) Handle(ctx context.Context, c RevokeKey) (struct{}, error) {
	if _, err := h.s.change(ctx, c.App); err != nil {
		return struct{}{}, err
	}
	k, err := h.s.Store.DeleteKey(ctx, c.App, c.ID)
	if err != nil {
		return struct{}{}, err
	}
	return struct{}{}, audit.Record(ctx, h.s.Audit, c.App, audit.RevokeKey, audit.Key, k.ID, map[string]any{"name": k.Name, "admin": k.Admin})
}

// RevokeKey deletes a key.
func (s *Service) RevokeKey(ctx context.Context, app, id string) error {
	_, err := changed(ctx, s, s.useCases().revokeKey, RevokeKey{App: app, ID: id})
	return err
}

// Keys lists the keys of an app, the oldest first.
func (s *Service) Keys(ctx context.Context, app string) ([]Key, error) {
	if _, err := s.Store.App(ctx, app); err != nil {
		return nil, err
	}
	return s.Store.Keys(ctx, app)
}
