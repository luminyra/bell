import { StatusPill } from "@luminyra/console/cells";
import { DataTable } from "@luminyra/console/data-table/data-table";
import type { Person as Of } from "@luminyra/console/embed";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { Facts } from "@luminyra/console/facts";
import { columns } from "@luminyra/console/lib/table";
import { moreLink } from "@luminyra/console/overview";
import { List, Section } from "@luminyra/console/section";
import { When } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { TemplateTile, useChannelName, useEvent } from "@/components/labels";
import { Ends } from "@/features/notifications/ends";
import { useApp } from "@/hooks/use-apps";
import type { NotificationView, Preferences as Shape } from "@/lib/api";
import { languageName } from "@/lib/format";
import { latestQuery, preferencesQuery } from "@/lib/queries";
import { isQuiet, nowIn } from "@/lib/quiet";
import { searchRecipient } from "@/lib/recipient";

// Person is what bell knows of one user of one app, for the page about a user
// in a unified console: what it sent them last and what they chose. It shows
// no address: those of a notification are on its own page, masked for viewers.
export function Person({ app, user }: Of) {
  const { t } = useTranslation();
  if (!useApp(app)) return <p className="text-sm text-muted-foreground">{t("embed.unserved", { name: "bell" })}</p>;
  return (
    <div className="grid grid-cols-1 items-start gap-5 xl:grid-cols-[minmax(0,1fr)_22rem]">
      <Latest app={app} user={user} />
      <Preferences app={app} user={user} />
    </div>
  );
}

function Latest({ app, user }: Of) {
  const { t } = useTranslation();
  const event = useEvent();
  const q = useQuery(latestQuery(app, user));
  const col = columns<NotificationView>();
  const cols = col.columns([
    col.display({
      id: "template",
      header: t("fields.template"),
      cell: ({ row: { original: n } }) => (
        <span className="flex min-w-0 items-center gap-2.5">
          <TemplateTile name={n.notification.template} />
          <span className="flex min-w-0 flex-col">
            <Link to="/apps/$app/notifications/$id" params={{ app, id: n.notification.id }} className="text-link block truncate font-medium">{n.notification.template}</Link>
            {event(n.notification.template) && <span className="truncate text-xs text-muted-foreground">{event(n.notification.template)}</span>}
          </span>
        </span>
      ),
    }),
    col.display({ id: "deliveries", header: t("notifications.deliveries"), meta: { wide: true }, cell: ({ row: { original: n } }) => <Ends of={n} /> }),
    col.display({ id: "time", header: t("common.created"), meta: { align: "right" }, cell: ({ row: { original: n } }) => <When value={n.notification.createTime} /> }),
  ]);
  return (
    // Whom the list is of goes there in memory, not in the address.
    <Section flush title={t("nav.pages.notifications")} action={!!q.data?.length && <Link to="/apps/$app/notifications" params={{ app }} onClick={() => searchRecipient(app, user)} className={moreLink}>{t("embedded.allNotifications")}</Link>}>
      <DataTable columns={cols} rowId={(n) => n.notification.id} data={q.data} loading={q.isPending} error={q.error} empty={t("embedded.noNotifications")} />
    </Section>
  );
}

function Preferences({ app, user }: Of) {
  const { t } = useTranslation();
  const q = useQuery(preferencesQuery(app, user));
  return (
    <Section flush={!q.data} title={t("embedded.preferences")} action={q.data && <Link to="/apps/$app/preferences" params={{ app }} search={{ user }} className={moreLink}>{t("embedded.choices")}</Link>}>
      {q.error ? <ErrorAlert error={q.error} className="m-4 w-auto" /> : q.data ? <Chosen app={app} preferences={q.data} /> : <List loading />}
    </Section>
  );
}

function Chosen({ app: id, preferences: p }: { app: string; preferences: Shape }) {
  const { t } = useTranslation();
  const channelName = useChannelName();
  const app = useApp(id);
  const { start, end } = p.quietHours ?? {};
  const out = p.optOuts ?? [];
  return (
    <Facts
      items={[
        [t("preferences.language"), p.locale ? languageName(p.locale) : app ? t("preferences.appDefault", { name: languageName(app.defaultLocale) }) : ""],
        [t("preferences.timeZone"), p.timeZone || "UTC"],
        [
          t("preferences.quiet"),
          start && end ? (
            <span key="quiet" className="flex flex-wrap items-center gap-x-3 gap-y-1 tabular-nums">
              {start} – {end}
              {isQuiet(start, end, nowIn(p.timeZone ?? "")) && <StatusPill tone="info">{t("preferences.quietNow")}</StatusPill>}
            </span>
          ) : (
            t("embedded.noQuiet")
          ),
        ],
        [
          t("preferences.out"),
          out.length ? (
            <ul key="out" className="flex flex-col gap-1">
              {out.map((o) => (
                <li key={`${o.category} ${o.channel}`}>
                  {o.category} <span className="text-muted-foreground">{!o.channel || o.channel === "CHANNEL_UNSPECIFIED" ? t("embedded.everyChannel") : channelName(o.channel)}</span>
                </li>
              ))}
            </ul>
          ) : (
            t("embedded.nothingOut")
          ),
        ],
      ]}
    />
  );
}
