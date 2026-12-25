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
	return stored.Binding("channel", v.App, string(v.Channel), strconv.Itoa(v.Number), strconv.FormatInt(v.Revision, 10))
}

// ErrUnreadable marks settings that the database has in a form that this
// version of bell cannot read, such as after a change by hand.
var ErrUnreadable = errors.New("the stored settings cannot be read")

// SealedWardKey is the ward key as values that are stored. It goes to ward
// alone, whose address is in bell's configuration, so that there is nothing
// else to bind it to.
func (a App) SealedWardKey() stored.Values { return stored.Values{Sealed: a.WardKey} }

// OpenWardKey returns the ward key, empty without one, or stored.ErrSealed.
func (a App) OpenWardKey(sealer stored.Sealer) (string, error) {
	values, err := a.SealedWardKey().Secrets(sealer, WardKeyBinding(a.ID))
	return values[wardKey], err
}

const wardKey = "ward_key"

// WardKeyBinding is what the ward key of app is sealed with.
func WardKeyBinding(app string) string { return stored.Binding("ward", app) }

// Reveal returns all settings of v, its secrets among them, or
// stored.ErrSealed or its Problem.
func (v Version) Reveal(sealer stored.Sealer) (map[string]string, error) {
	if v.Problem != nil {
		return nil, v.Problem
	}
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
