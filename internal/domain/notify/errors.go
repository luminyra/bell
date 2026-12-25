package notify

import (
	"errors"

	"github.com/luminyra/errs"
)

// The errors of the domain. Each has a stable code, the reason of an API
// error, and a message meant for whoever reads the response.
var (
	ErrNotFound        = sentinel("BELL_NOT_FOUND", "No such notification.")
	ErrUnknownTemplate = sentinel("BELL_UNKNOWN_TEMPLATE", "No template has that name.")
	ErrUnknownApp      = sentinel("BELL_UNKNOWN_APP", "bell serves no such app.")
	ErrTemplateExists  = sentinel("BELL_TEMPLATE_EXISTS", "The app has a template of that name in the database.")
	ErrTemplateChanged = sentinel("BELL_TEMPLATE_CHANGED", "The template was changed meanwhile. Read it again.")
	ErrInvalid         = sentinel("BELL_INVALID_ARGUMENT", "The request is invalid.")
	ErrRateLimited     = sentinel("BELL_RATE_LIMITED", "Too many notifications. Try again later.")
	// ErrUserDeleted refuses what is for a user that ward deleted.
	ErrUserDeleted = sentinel("BELL_USER_DELETED", "The user was deleted.")
	// ErrThreadClosed refuses a notification of a thread that was closed
	// before it came.
	ErrThreadClosed  = sentinel("BELL_THREAD_CLOSED", "What the notification asks for was settled.")
	ErrNotResendable = sentinel("BELL_NOT_RESENDABLE", "Only a failed or throttled delivery of a notification that has not expired can be sent again.")
)

// ErrUnknownVersion marks a version that a template does not have.
var ErrUnknownVersion = errs.Wrap(ErrUnknownTemplate, "no such version", errs.Public.Attr("The template has no such version."))

// Field names the request field an error is about.
const Field errs.Key[string] = "field"

// Moot reports whether err refuses a notification that nobody needs any
// more: its user was deleted, or what it asks for was settled. Neither is a
// failure of bell's.
func Moot(err error) bool {
	return errors.Is(err, ErrUserDeleted) || errors.Is(err, ErrThreadClosed)
}

func sentinel(code, public string) error {
	return errs.Sentinel(code, errs.Code.Attr(code), errs.Public.Attr(public))
}

// Invalid returns an error matching ErrInvalid about field, with message
// for whoever reads the response.
func Invalid(field, message string) error {
	return errs.Wrap(ErrInvalid, message, errs.Public.Attr(message), Field.Attr(field))
}
