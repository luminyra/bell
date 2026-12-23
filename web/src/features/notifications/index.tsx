import { ComboboxDropdown } from "@luminyra/console/combobox-dropdown";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { columns } from "@luminyra/console/lib/table";
import { PageHeader } from "@luminyra/console/page-header";
import { Segmented } from "@luminyra/console/segmented";
import { Button } from "@luminyra/console/ui/button";
import { Card } from "@luminyra/console/ui/card";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@luminyra/console/ui/input-group";
import { Clip, When } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi, Link } from "@tanstack/react-router";
import { RefreshCw, Search } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { DateRangePicker } from "@luminyra/console/date-picker";
import { ChannelIcon, DeliveryState, NotificationState, TemplateTile, useChannelName, useEvent, useRecipient } from "@/components/labels";
import { Pick } from "@/components/pick";
import { channels, deliveryStates, type NotificationView, notificationStates } from "@/lib/api";
import { active, type NotificationFilter } from "@/lib/filters";
import { toDay } from "@/lib/format";
import { configuredQuery, notificationsQuery, templatesQuery, usePages } from "@/lib/queries";
import { lastRecipient, searchRecipient } from "@/lib/recipient";

const page = getRouteApi("/apps/$app/notifications");

// Notifications lists what an app asked bell to send, the newest first, and
// finds some of it.
export function Notifications() {
  const { app } = page.useParams();
  return <List key={app} app={app} />;
}

function List({ app }: { app: string }) {
  const { t } = useTranslation();
  const search = page.useSearch();
  const navigate = page.useNavigate();
  const [recipient, setRecipient] = useState(() => lastRecipient(app));
  const filter: NotificationFilter = { ...search, ...(recipient ? { recipient } : {}) };
  const list = usePages(notificationsQuery(app, filter));
  const own = useQuery(templatesQuery(app)).data ?? [];
  const configured = useQuery(configuredQuery).data ?? [];
  const templates = [...new Set([...own.map((x) => x.name), ...configured.map((x) => x.name), ...(search.template ? [search.template] : [])])].sort();
  const channelName = useChannelName();
  const recipientOf = useRecipient();
  const event = useEvent();
  const set = (change: NotificationFilter) => void navigate({ to: "/apps/$app/notifications", params: { app }, search: { ...search, ...change }, replace: true });
  const find = (next: string) => {
    searchRecipient(app, next);
    setRecipient(next);
  };
  // The two states an operator looks for most, a press away.
  const quick = search.delivery === undefined ? "all" : search.delivery === "FAILED" || search.delivery === "PENDING" ? search.delivery : undefined;
  const col = columns<NotificationView>();
  const cols = col.columns([
    col.display({
      id: "template",
      header: t("fields.template"),
      cell: ({ row: { original: n } }) => (
        <span className="flex min-w-0 items-center gap-2.5">
          <TemplateTile name={n.notification.template} />
          <span className="flex min-w-0 flex-col">
            <Link to="/apps/$app/notifications/$id" params={{ app, id: n.notification.id }} className="text-link block truncate font-medium">
              {n.notification.template}
            </Link>
            {event(n.notification.template) && <span className="truncate text-xs text-muted-foreground">{event(n.notification.template)}</span>}
          </span>
        </span>
      ),
    }),
    col.display({
      id: "recipient",
      header: t("fields.recipient"),
      cell: ({ row: { original: n } }) => {
        const [first, ...more] = recipientOf(n.notification.recipient);
        if (!first) return <span className="text-muted-foreground">—</span>;
        return (
          <span className="flex min-w-0 flex-col">
            <Clip max="max-w-56">{first[1]}</Clip>
            <span className="max-w-56 truncate text-xs text-muted-foreground xl:max-w-96">{[first[0], ...more.map((m) => m[1])].join(" · ")}</span>
          </span>
        );
      },
    }),
    col.display({
      id: "deliveries",
      header: t("notifications.deliveries"),
      meta: { wide: true },
      cell: ({ row: { original: n } }) =>
        n.notification.deliveries?.length ? (
          <ul className="flex flex-wrap gap-x-4 gap-y-1.5">
            {n.notification.deliveries.map((d) => (
              <li key={d.id} className="inline-flex items-center gap-1.5" title={channelName(d.channel)}>
                <ChannelIcon channel={d.channel} />
                <span className="sr-only">{channelName(d.channel)}</span>
                <DeliveryState state={d.state} />
              </li>
            ))}
          </ul>
        ) : (
          <span className="inline-flex">
            <NotificationState state={n.notification.state} />
          </span>
        ),
    }),
    col.display({ id: "time", header: t("common.created"), meta: { align: "right" }, cell: ({ row: { original: n } }) => <When value={n.notification.createTime} /> }),
  ]);
  return (
    <>
      <PageHeader
        title={t("nav.pages.notifications")}
        description={t("notifications.description")}
        actions={
          <Button variant="outline" onClick={() => void list.refetch()} disabled={list.cursor.loading}>
            <RefreshCw />
            {t("common.refresh")}
          </Button>
        }
      />
      <Card className="gap-0 py-0">
        <div className="px-4 pt-4 sm:px-6">
          <Segmented label={t("notifications.quick.label")} value={quick} onChange={(v) => set({ delivery: v === "all" ? undefined : v })} items={(["all", "FAILED", "PENDING"] as const).map((value) => ({ value, label: t(`notifications.quick.${value}`) }))} />
        </div>
        <div className="grid gap-2 p-4 sm:grid-cols-2 sm:px-6 lg:grid-cols-3">
          <FindRecipient key={recipient} value={recipient} onFind={find} />
          <ComboboxDropdown aria-label={t("fields.template")} placeholder={t("notifications.anyTemplate")} items={templates.map((value) => ({ value, label: value }))} value={search.template ?? ""} onChange={(v) => set({ template: v || undefined })} />
          <DateRangePicker clearable aria-label={t("filters.dates")} placeholder={t("filters.anyDate")} max={toDay(new Date())} from={search.from} to={search.to} onChange={(from, to) => set({ from, to })} />
          <Pick label={t("fields.channel")} all={t("notifications.anyChannel")} items={channels.map((value) => ({ value, label: channelName(value) }))} value={search.channel} onChange={(channel) => set({ channel })} />
          <Pick label={t("notifications.deliveryState")} all={t("notifications.anyDelivery")} items={deliveryStates.map((value) => ({ value, label: t(`delivery.DELIVERY_STATE_${value}`) }))} value={search.delivery} onChange={(delivery) => set({ delivery })} />
          <div className="flex gap-2">
            <Pick className="min-w-0 flex-1" label={t("notifications.state")} all={t("notifications.anyState")} items={notificationStates.map((value) => ({ value, label: t(`notification.NOTIFICATION_STATE_${value}`) }))} value={search.state} onChange={(state) => set({ state })} />
            <Button
              variant="ghost"
              disabled={!active(filter)}
              onClick={() => {
                find("");
                void navigate({ to: "/apps/$app/notifications", params: { app }, search: {}, replace: true });
              }}
            >
              {t("common.clear")}
            </Button>
          </div>
        </div>
        <DataTable error={list.error} key={JSON.stringify(filter)} columns={cols} rowId={(n) => n.notification.id} cursor={list.cursor} loading={list.loading} empty={active(filter) ? t("common.noMatches") : t("notifications.none")} />
      </Card>
    </>
  );
}

function FindRecipient({ value, onFind }: { value: string; onFind: (recipient: string) => void }) {
  const { t } = useTranslation();
  const [text, setText] = useState(value);
  const find = () => text.trim() !== value && onFind(text.trim());
  return (
    <form role="search" onSubmit={(e) => { e.preventDefault(); find(); }}>
      <InputGroup>
        <InputGroupAddon>
          <Search />
        </InputGroupAddon>
        <InputGroupInput type="search" autoComplete="off" aria-label={t("notifications.find")} title={t("notifications.findHint")} placeholder={t("notifications.find")} value={text} onChange={(e) => { setText(e.target.value); if (!e.target.value && value) onFind(""); }} onBlur={find} />
      </InputGroup>
    </form>
  );
}
