package notify_test

import (
	"testing"
	"time"

	"github.com/luminyra/bell/internal/domain/notify"
	"github.com/luminyra/writ/writtest"
)

func TestDeliveryEvents(t *testing.T) {
	at := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	quiet := at.Add(time.Hour)
	d := notify.NewDelivery("d-1", "n-1", notify.SMS, at)
	d.DeliverTime = quiet
	d.Plan()
	skipped := notify.NewDelivery("d-2", "n-1", notify.Email, at)
	skipped.Skip(notify.ReasonOptedOut)
	skipped.Plan()
	if events := skipped.PullEvents(); len(events) != 0 || skipped.State != notify.Skipped {
		t.Errorf("skipped: %v", events)
	}
	events := d.PullEvents()
	writtest.AssertNames(t, events, notify.EventDeliveryPlanned)
	if p := events[0].(*notify.DeliveryPlanned); p.Aggregate != "d-1" || p.Version != 1 || !p.DeliverAt.Equal(quiet) || !p.At.Equal(at) {
		t.Errorf("planned: %+v", p)
	}

	n := notify.Notification{ID: "n-1", App: "a", Recipient: notify.Recipient{UserID: "u"}, Template: "t", Category: "c"}
	loaded := notify.Delivery{Root: d.Root, NotificationID: "n-1", Channel: notify.SMS, State: notify.Pending, Attempts: 1}
	loaded.Retry("timeout", at)
	if loaded.Error != "timeout" || len(loaded.PullEvents()) != 0 {
		t.Errorf("retry: %+v", loaded)
	}
	loaded.Finish(n, notify.Sent, "", "", at.Add(time.Minute))
	if loaded.Error != "" || loaded.State != notify.Sent {
		t.Errorf("sent keeps no error: %+v", loaded)
	}
	loaded.Finish(n, notify.Failed, notify.ReasonUndelivered, "GONE", at.Add(2*time.Minute))
	events = loaded.PullEvents()
	writtest.AssertNames(t, events, notify.EventDeliveryFinished, notify.EventDeliveryFinished)
	f, _ := writtest.Find[*notify.DeliveryFinished](events[1:])
	if f.ID == "" || f.ID == events[0].(*notify.DeliveryFinished).ID || f.App != "a" || f.UserID != "u" || f.State != notify.Failed ||
		f.Reason != notify.ReasonUndelivered || f.Attempts != 1 || f.Aggregate != "d-1" || loaded.Error != "GONE" {
		t.Errorf("finished: %+v", f)
	}

	added := notify.ItemAdded(notify.InboxItem{ID: "d-3", CreateTime: at}, 4)
	read := notify.Read("a", "u", []string{"d-3"}, false, time.Time{}, 3, at)
	if added.Aggregate != "d-3" || added.Unread != 4 || !added.At.Equal(at) || read.Aggregate != "a/u" || read.Unread != 3 || added.ID == read.ID {
		t.Errorf("inbox: %+v %+v", added, read)
	}
	if a := notify.NewAccepted(n); a.Aggregate != "n-1" || a.EventName() != notify.EventNotificationAccepted {
		t.Errorf("accepted: %+v", a)
	}
}
