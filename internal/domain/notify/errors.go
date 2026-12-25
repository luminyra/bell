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
	ErrThreadClosed = sentinel("BELL_THREAD_CLOSED", "What the notification asks for was settled.")
	// ErrAppExists refuses to add an app that bell serves already, and
	// ErrAppInUse to delete one whose users have notifications.
	ErrAppExists = sentinel("BELL_APP_EXISTS", "bell serves the app already.")
	ErrAppInUse  = sentinel("BELL_APP_IN_USE", "The app has notifications or users' settings. Disable it instead.")
	// ErrAppUnusable refuses a notification while the settings of its app cannot
	// be read, for the caller to try again.
	ErrAppUnusable = sentinel("BELL_APP_UNUSABLE", "The settings of the app cannot be read, so bell cannot take its notifications now. Try again later.")
	// ErrUnknownChannel marks a channel that an app has not set up.
	ErrUnknownChannel = sentinel("BELL_UNKNOWN_CHANNEL", "The app has not set up that channel.")
	ErrUnknownKey     = sentinel("BELL_UNKNOWN_KEY", "The app has no such key.")
	// ErrSettingsChanged refuses a change of settings that somebody else
	// changed since they were read.
	ErrSettingsChanged = sentinel("BELL_SETTINGS_CHANGED", "The settings were changed meanwhile. Read them again.")
	// ErrWardUnavailable marks a check that needs ward's answer.
	ErrWardUnavailable = sentinel("BELL_WARD_UNAVAILABLE", "ward did not answer, so this could not be checked. Try again.")
	ErrNotResendable   = sentinel("BELL_NOT_RESENDABLE", "Only a failed or throttled delivery of a notification that has not expired can be sent again.")
)

// ErrUnknownVersion marks a version that a template does not have.
var ErrUnknownVersion = errs.Wrap(ErrUnknownTemplate, "no such version", errs.Public.Attr("The template has no such version."))

// ErrUnknownChannelVersion marks a version of its settings that a channel does
// not have, or no more.
var ErrUnknownChannelVersion = errs.Wrap(ErrUnknownChannel, "no such version", errs.Public.Attr("The channel has no such version, or no more."))

// Field names the request field an error is about.
const Field errs.Key[string] = "field"

// InternalAddress refuses a setting, field, whose address bell does not call.
// It matches ErrInvalid, with a code of its own.
func InternalAddress(field string) error {
	message := "The address in " + field + " is in an internal network, which bell does not call unless channels.allow_networks in its configuration lists it."
	return errs.Wrap(ErrInvalid, message, errs.Code.Attr("BELL_INTERNAL_ADDRESS"), errs.Public.Attr(message), Field.Attr(field))
}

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
