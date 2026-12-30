package notify

import (
	"slices"
	"strings"
)

// WardTextCode is the template of a one-time code that ward asks bell to
// text. bell words it, so an app may change its texts and the parameters of
// its provider's template.
const WardTextCode = "ward.sms.code"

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

// ConfidentialTemplates are the templates of ward's mail whose data lets
// whoever reads it into an account. bell keeps that data encrypted, shows it
// to no one, and deletes it when the notification ends.
var ConfidentialTemplates = []string{WardMailLink, WardMailCode}

// SecretTemplates are all templates whose data lets whoever reads it into an
// account. Unlike the mail, a text's data is kept as it is until it expires,
// since the text may be sent again until then.
var SecretTemplates = append([]string{WardTextCode}, ConfidentialTemplates...)

// WardMailTemplates are the templates of ward's mail.
var WardMailTemplates = []string{WardMailLink, WardMailCode, WardMailNotice}

// WardMail reports whether template is, or is named like, one of the
// templates of ward's mail.
func WardMail(template string) bool { return strings.HasPrefix(template, wardMailPrefix) }

// Confidential reports whether n is of one of ConfidentialTemplates.
func (n Notification) Confidential() bool {
	return n.Template == WardMailLink || n.Template == WardMailCode
}

// Secret reports whether n is of one of SecretTemplates: its data is shown
// to nobody.
func (n Notification) Secret() bool { return slices.Contains(SecretTemplates, n.Template) }

// Hands reports whether c hands a notification to the app's backend, or keeps
// it where the backend can read it, rather than to its recipient alone.
func (c Channel) Hands() bool { return c == Webhook || c == Inbox }
