// Package operators says what bell does for the app that operators sign in to,
// console.app: it tells them of what waits for them in the platform's services,
// and nothing else.
//
// The people who set up bell's channels are not those who may read the
// operators' messages. A channel hands what it sends to whichever server its
// settings name, so whatever goes through a channel of this app can be read by
// anybody with an admin role in bell: a sign-in code that ward texts would let
// them sign in as an operator of every service. So all that goes out for the app
// is on the lists here, and what is on none is refused, wherever it comes from:
// a new source of notifications reaches operators only once its templates are
// registered here, which is the place to ask what the notices give away.
package operators

import (
	"slices"

	"github.com/luminyra/bell/internal/application/templates"
	"github.com/luminyra/bell/internal/domain/notify"
)

// notice is what may be sent with a template.
type notice struct {
	// source is the notify.Thread.Source of what it asks for, empty for one
	// that asks for nothing.
	source string
	// data are all the values that it may have. They are on the servers of the
	// channels, so none is anything to keep from an admin of bell.
	data []string
}

var (
	report  = []string{"app", "kind", "report", "url"}
	notices = map[string]notice{
		templates.LarkReport.Name:          {"lark", report},
		templates.MurmurPostReport.Name:    {"murmur", report},
		templates.MurmurCommentReport.Name: {"murmur", report},
		// An operator tests the inbox with it, in fixed words.
		templates.ChannelTest.Name: {"", []string{"app"}},
	}
)

// Category is that of the notices, which operators may turn off but for the
// inbox.
var Category = templates.Reports.Name

// Channels are the channels of these notices. The app has no other: no text
// messages above all, which carry codes, and none to a group or a program.
var Channels = []notify.Channel{notify.Inbox, notify.Email, notify.Push}

// Uses reports whether the app may have channel c.
func Uses(c notify.Channel) bool { return slices.Contains(Channels, c) }

// Takes reports whether n is one of the notices: with a registered template, of
// the source that it was registered for, with no other values than its own, and
// to an operator rather than to an address that somebody named.
func Takes(n notify.Notification) bool {
	x, ok := notices[n.Template]
	if !ok || x.source != n.Thread.Source() {
		return false
	}
	for name := range n.Data {
		if !slices.Contains(x.data, name) {
			return false
		}
	}
	r := n.Recipient
	return r.UserID != "" && r.Email == "" && r.Phone == "" && len(r.Chats) == 0
}
