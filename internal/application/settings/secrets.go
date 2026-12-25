package settings

import (
	"errors"
	"strconv"

	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/conf/stored"
)

// Binding is what the secrets of v are sealed with, so that they open nowhere
// else.
func (v Version) Binding() string {
	return stored.Binding("channel", v.App, string(v.Channel), strconv.Itoa(v.Number))
}

// WardKeyBinding is what the ward key of app is sealed with.
func WardKeyBinding(app string) string { return stored.Binding("ward", app) }

// Reveal returns all settings of v, its secrets among them, or
// stored.ErrSealed.
func (v Version) Reveal(sealer stored.Sealer) (map[string]string, error) {
	return v.Open(sealer, v.Binding())
}

// Refused returns err as an operator is told of it, if it says what is wrong
// with a setting.
func Refused(err error) error {
	if bad, ok := errors.AsType[*stored.Error](err); ok {
		return notify.Invalid(bad.Setting, bad.Message)
	}
	return err
}
