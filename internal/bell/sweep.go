package bell

import (
	"context"
	"log/slog"
	"time"

	"github.com/luminyra/bell/internal/adapter/ward"
	"github.com/luminyra/bell/internal/application/settings"
	"github.com/luminyra/ioc"
	"github.com/luminyra/wake"
	"github.com/luminyra/ward/sdk/go/apps"
)

// newSweep deletes the apps that ward deleted without bell hearing of it.
func newSweep(c *ioc.Container) *apps.Sweep {
	set, audit := c.Need[*settings.Service](), c.Need[*wake.Recorder]()
	return &apps.Sweep{
		Directory: &c.Need[*ward.Profiles]().Directory, Witness: c.Need[Config]().Console.App, Logger: c.Need[*slog.Logger](),
		Apps: func(ctx context.Context) ([]string, error) {
			list, err := set.Apps(ctx)
			ids := make([]string, len(list))
			for i, a := range list {
				ids[i] = a.ID
			}
			return ids, err
		},
		Begun:  func(ctx context.Context) ([]string, error) { return deletedLately(ctx, audit) },
		Remove: func(ctx context.Context, app string) error { return set.AppGone(ctx, app, emptyBatch) },
	}
}

// deletedLately returns the apps that went in the last week because ward deleted
// them. An app goes first and what was kept of it after, which a restart may have
// cut short.
func deletedLately(ctx context.Context, audit *wake.Recorder) ([]string, error) {
	page, err := audit.Query(ctx, wake.Query{
		ActorKind: wake.System, ActorID: "ward", Action: "app.delete", Since: time.Now().Add(-7 * 24 * time.Hour), Limit: wake.MaxLimit,
	})
	ids := make([]string, len(page.Events))
	for i, e := range page.Events {
		ids[i] = e.Stream
	}
	return ids, err
}
