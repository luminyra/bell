// Package audit names what bell records of the changes that operators, and
// callers with an app's admin key, make: which app, what they did and to
// what. Who did it comes from the wake.Origin that the API puts in the
// context. The records are github.com/luminyra/wake events in a stream per
// app; a command that records with the context of its transaction commits
// the change and its record together.
package audit

import (
	"context"

	"github.com/luminyra/wake"
)

// The actions.
const (
	CreateTemplate   = "template.create"
	UpdateTemplate   = "template.update"
	PublishTemplate  = "template.publish"
	RollbackTemplate = "template.rollback"
	TestTemplate     = "template.test"
	ResendDelivery   = "delivery.resend"

	CreateApp       = "app.create"
	UpdateApp       = "app.update"
	SetWardKey      = "app.ward_key"
	DeleteApp       = "app.delete"
	CreateKey       = "key.create"
	RevokeKey       = "key.revoke"
	CreateChannel   = "channel.create"
	UpdateChannel   = "channel.update"
	EnableChannel   = "channel.enable"
	DisableChannel  = "channel.disable"
	RollbackChannel = "channel.rollback"
	DeleteChannel   = "channel.delete"
	TestChannel     = "channel.test"
)

// The types of resources.
const (
	Template     = "template"
	Notification = "notification"
	App          = "app"
	Key          = "key"
	Channel      = "channel"
)

// Recorder records events; *wake.Recorder is one.
type Recorder interface {
	Record(ctx context.Context, e wake.Event) (wake.Event, error)
}

// Record records that action succeeded on a resource of app. A nil r
// records nothing.
func Record(ctx context.Context, r Recorder, app, action, kind, id string, attrs map[string]any) error {
	return RecordOutcome(ctx, r, app, action, kind, id, wake.Success, "", attrs)
}

// RecordOutcome records what came of action on a resource of app.
func RecordOutcome(ctx context.Context, r Recorder, app, action, kind, id string, outcome wake.Outcome, reason string, attrs map[string]any) error {
	if r == nil {
		return nil
	}
	_, err := r.Record(ctx, wake.Event{
		Stream: app, Action: action, Resource: wake.Resource{Type: kind, ID: id}, Outcome: outcome, Reason: reason, Attrs: attrs,
	})
	return err
}
