// Package event is github.com/luminyra/bell/event under the path it had
// before it became a module of its own.
//
// Deprecated: import github.com/luminyra/bell/event, whose names are the
// same.
package event

import "github.com/luminyra/bell/event"

// The types of event.
const (
	InboxCreated     = event.InboxCreated
	InboxRead        = event.InboxRead
	DeliveryFinished = event.DeliveryFinished
	Notification     = event.Notification
)

// The subject prefix and the headers of an event published to NATS.
const (
	DefaultSubjectPrefix = event.DefaultSubjectPrefix
	HeaderType           = event.HeaderType
	HeaderApp            = event.HeaderApp
	HeaderUser           = event.HeaderUser
)

var (
	// Types lists every type bell sends.
	Types = event.Types
	// ErrMalformed marks a body that is not an event.
	ErrMalformed = event.ErrMalformed
)

// The types of an event's body.
type (
	Type             = event.Type
	Message[D any]   = event.Message[D]
	InboxItemData    = event.InboxItemData
	InboxReadData    = event.InboxReadData
	DeliveryData     = event.DeliveryData
	NotificationData = event.NotificationData
)

// Subject returns the NATS subject of the events of type t of app.
func Subject(prefix, app string, t Type) string { return event.Subject(prefix, app, t) }

// Subjects returns the NATS subject filter of every event of app.
func Subjects(prefix, app string) string { return event.Subjects(prefix, app) }

// TypeOf returns the type of the event in body.
func TypeOf(body []byte) (Type, error) { return event.TypeOf(body) }

// Decode decodes body, the event whose ID is id.
func Decode[D any](id string, body []byte) (Message[D], error) { return event.Decode[D](id, body) }
