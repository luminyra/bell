package notify

import "strings"

// The templates of the mail that ward hands to bell worded, one per kind.
// Only ward's hook sends them: no backend may name them, and nothing
// replaces them.
const (
	// WardMailLink is a mail with a link that acts for the account, such as
	// one that resets its password.
	WardMailLink = wardMailPrefix + "link"
	// WardMailCode is a mail with a one-time code.
	WardMailCode = wardMailPrefix + "code"
	// WardMailNotice is a mail that tells of a change and holds no secret.
	WardMailNotice = wardMailPrefix + "notice"

	wardMailPrefix = "ward.mail."
)

// ConfidentialTemplates are the templates of notifications whose data lets
// whoever reads it into an account. bell keeps that data encrypted, shows it
// to no one, and deletes it when the notification ends.
var ConfidentialTemplates = []string{WardMailLink, WardMailCode}

// WardMailTemplates are the templates of ward's mail.
var WardMailTemplates = []string{WardMailLink, WardMailCode, WardMailNotice}

// WardMail reports whether template is, or is named like, one of the
// templates of ward's mail.
func WardMail(template string) bool { return strings.HasPrefix(template, wardMailPrefix) }

// Confidential reports whether n is of one of ConfidentialTemplates.
func (n Notification) Confidential() bool {
	return n.Template == WardMailLink || n.Template == WardMailCode
}
