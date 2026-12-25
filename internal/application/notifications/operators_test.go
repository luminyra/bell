//go:build integration

package notifications_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/luminyra/bell/internal/application/notifications"
	"github.com/luminyra/bell/internal/domain/notify"
)

// What was accepted for an app before console.app named it, such as a code,
// goes nowhere after, at whichever step it is.
func TestWhatWasAcceptedForOperators(t *testing.T) {
	ctx := t.Context()
	draft := notifications.Draft{Recipient: notify.Recipient{UserID: "u", Phone: "+8613800138000"}, Template: "s"}
	for _, step := range []string{"accepted", "planned"} {
		s, st := setup(t)
		n, _, err := s.Send(ctx, "a", draft)
		if err != nil {
			t.Fatal(err)
		}
		if step == "planned" {
			if err := s.Plan(ctx, string(st.take()[0].Payload)); err != nil {
				t.Fatal(err)
			}
		}
		s.ConsoleApp = "a"
		run(t, s, st)
		got := states(t, s, n.ID)
		if len(got) == 0 || slices.ContainsFunc(got, func(x string) bool { return x != "sms skipped not_allowed" && x != "email skipped not_allowed" }) {
			t.Errorf("%s: %v", step, got)
		}
		if _, _, err := s.Send(ctx, "a", draft); !errors.Is(err, notify.ErrInvalid) {
			t.Errorf("%s: taken: %v", step, err)
		}
	}
}
