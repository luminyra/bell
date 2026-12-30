package settings

import (
	"errors"
	"strconv"

	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/conf/stored"
	"github.com/luminyra/ward/sdk/go/apps"
)

// Binding is what the secrets of v are sealed with, so that they open nowhere
// else.
func (v Version) Binding() string {
	return stored.Binding("channel", v.App, string(v.Channel), strconv.Itoa(v.Number), strconv.FormatInt(v.Revision, 10))
}

// ErrUnreadable marks settings that the database has in a form that this
// version of bell cannot read, such as after a change by hand.
var ErrUnreadable = errors.New("the stored settings cannot be read")

// OpenWardKey returns the ward key, empty without one, or stored.ErrSealed.
func (a App) OpenWardKey(sealer stored.Sealer) (string, error) {
	return apps.OpenWardKey(sealer, a.ID, a.WardKey)
}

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
