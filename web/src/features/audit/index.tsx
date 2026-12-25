import { StatusPill, type Tone } from "@luminyra/console/cells";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { useHost } from "@luminyra/console/embed";
import { EntityIcon } from "@luminyra/console/entity-icon";
import { FilterField, Filters, PickFilter, RangeFilter } from "@luminyra/console/filters";
import { columns } from "@luminyra/console/lib/table";
import { PageHeader } from "@luminyra/console/page-header";
import { Card } from "@luminyra/console/ui/card";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@luminyra/console/ui/input-group";
import { Clip, When } from "@luminyra/console/when";
import { getRouteApi, Link } from "@tanstack/react-router";
import { FilePlus2, FlaskConical, History, KeyRound, type LucideIcon, Pencil, Plus, Power, RotateCw, Search, Trash2, Undo2, Upload } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { ChannelName, useChannelName } from "@/components/labels";
import { Raw } from "@/components/raw";
import { useSession } from "@/context/session";
import { useApps } from "@/hooks/use-apps";
import type { AuditEvent, Channel } from "@/lib/api";
import { channelOf } from "@/lib/channel-form";
import { active, type AuditFilter } from "@/lib/filters";
import { toDay } from "@/lib/format";
import { auditQuery, usePages } from "@/lib/queries";

const page = getRouteApi("/audit");

const actions = ["template.create", "template.update", "template.publish", "template.rollback", "template.test", "delivery.resend", "channel.create", "channel.update", "channel.enable", "channel.disable", "channel.rollback", "channel.delete", "channel.test", "app.create", "app.update", "app.ward_key", "app.delete", "key.create", "key.revoke"] as const;
const outcomes: Record<string, Tone> = { success: "ok", failed: "bad", pending: "info" };

// Audit lists who changed what, the newest first.
export function Audit() {
  const { t } = useTranslation();
  const { me } = useSession();
  const filter = page.useSearch();
  // In a unified console the app is picked there, and is no filter of the page's.
  const hosted = !!useHost();
  const own = hosted ? { ...filter, app: undefined } : filter;
  const navigate = page.useNavigate();
  const apps = useApps().data ?? [];
  const list = usePages(auditQuery(filter));
  const set = (change: AuditFilter) => void navigate({ to: "/audit", search: { ...filter, ...change }, replace: true });
  const nameOf = (id?: string) => apps.find((a) => a.appId === id)?.name ?? id ?? "";
  const col = columns<AuditEvent>();
  const cols = col.columns([
    col.accessor("action", {
      header: t("audit.action"),
      cell: ({ row: { original: e } }) => (
        <span className="flex min-w-0 items-center gap-3">
          <ActionTile action={e.action} />
          <span className="flex min-w-0 flex-col gap-0.5">
            <span className="font-medium">{actionName(e.action, t)}</span>
            <Resource event={e} />
          </span>
        </span>
      ),
    }),
    col.accessor("appId", { header: t("fields.app"), meta: { className: "max-xl:hidden" }, cell: ({ getValue }) => <span className="whitespace-nowrap text-muted-foreground">{nameOf(getValue())}</span> }),
    col.accessor("actorId", {
      header: t("audit.who"),
      cell: ({ row: { original: e } }) => (
        <span className="flex min-w-0 flex-col gap-0.5">
          <button type="button" className="text-link min-w-0 text-left" title={t("audit.onlyActor")} onClick={() => set({ actor: e.actorId })}>
            <Clip max="max-w-28 2xl:max-w-44" className="font-mono text-xs">{e.actorId}</Clip>
          </button>
          <span className="text-xs text-muted-foreground">{e.actorKind === "user" ? (e.actorId === me.userId ? t("audit.you") : t("audit.operator")) : e.actorKind === "system" ? t(e.actorId === "import" ? "audit.import" : "audit.system") : t("audit.service")}</span>
        </span>
      ),
    }),
    col.accessor("outcome", { header: t("audit.outcome"), cell: ({ row: { original: e } }) => <StatusPill tone={outcomes[e.outcome] ?? "off"}>{e.outcome in outcomes ? t(`audit.outcomes.${e.outcome as "success"}`) : e.outcome}</StatusPill> }),
    col.display({ id: "details", header: t("audit.details"), meta: { wide: true }, cell: ({ row: { original: e } }) => <Details event={e} /> }),
    col.accessor("time", { header: t("common.time"), meta: { align: "right" }, cell: ({ getValue }) => <When value={getValue()} /> }),
  ]);
  return (
    <>
      <PageHeader title={t("nav.pages.audit")} description={t("audit.description")} />
      <Card className="gap-0 py-0">
        <Filters active={active(own)} onClear={() => void navigate({ to: "/audit", search: hosted ? { app: filter.app } : {}, replace: true })} search={<Actor key={filter.actor ?? ""} value={filter.actor ?? ""} onFind={(actor) => set({ actor: actor || undefined })} />}>
          {!hosted && <PickFilter label={t("fields.app")} items={apps.map((a) => ({ value: a.appId, label: a.name }))} value={filter.app} onChange={(app) => set({ app })} />}
          <PickFilter label={t("audit.action")} items={actions.map((value) => ({ value, label: actionName(value, t) }))} value={actions.find((a) => a === filter.action)} onChange={(action) => set({ action })} />
          <RangeFilter label={t("filters.dates")} max={toDay(new Date())} from={filter.from} to={filter.to} onChange={(from, to) => set({ from, to })} />
        </Filters>
        {filter.resource && <p className="border-b px-4 py-3 text-sm text-muted-foreground sm:px-5">{t("audit.onlyResource", { name: filter.resource })}</p>}
        <DataTable error={list.error} key={JSON.stringify(filter)} columns={cols} rowId={(e) => e.id} cursor={list.cursor} loading={list.loading} empty={active(own) ? t("common.noMatches") : t("audit.none")} />
      </Card>
    </>
  );
}

type T = (key: "audit.actions.template_create") => string;

// actionName words an action; one that the console does not know shows as
// it is.
function actionName(action: string, t: T): string {
  const key = `audit.actions.${action.replace(".", "_")}` as "audit.actions.template_create";
  return (actions as readonly string[]).includes(action) ? t(key) : action;
}

const marks: Record<string, LucideIcon> = { "template.create": FilePlus2, "template.update": Pencil, "template.publish": Upload, "template.rollback": Undo2, "template.test": FlaskConical, "delivery.resend": RotateCw, "channel.create": Plus, "channel.update": Pencil, "channel.enable": Power, "channel.disable": Power, "channel.rollback": Undo2, "channel.delete": Trash2, "channel.test": FlaskConical, "app.create": Plus, "app.update": Pencil, "app.ward_key": KeyRound, "app.delete": Trash2, "key.create": KeyRound, "key.revoke": KeyRound };

function ActionTile({ action }: { action: string }) {
  const Icon = marks[action] ?? History;
  const of = action.split(".")[0];
  return <EntityIcon kind={of === "channel" ? "channel" : of === "app" || of === "key" ? "application" : "template"} mark={<Icon />} />;
}

function Actor({ value, onFind }: { value: string; onFind: (id: string) => void }) {
  const { t } = useTranslation();
  const [text, setText] = useState(value);
  return (
    <form className="max-sm:w-full" onSubmit={(e) => { e.preventDefault(); onFind(text.trim()); }}>
      <FilterField id="actor" label={t("audit.findActor")} className="sm:w-64">
        <InputGroup className="h-8">
          <InputGroupAddon>
            <Search />
          </InputGroupAddon>
          <InputGroupInput id="actor" type="search" placeholder={t("audit.findActor")} value={text} onChange={(e) => setText(e.target.value)} onBlur={() => text.trim() !== value && onFind(text.trim())} />
        </InputGroup>
      </FilterField>
    </form>
  );
}

function Resource({ event: e }: { event: AuditEvent }) {
  const { t } = useTranslation();
  const channelName = useChannelName();
  if (!e.appId) return <Clip className="text-xs text-muted-foreground">{e.resourceId}</Clip>;
  if (e.resourceType === "template") {
    return (
      <Link to="/apps/$app/templates/$name" params={{ app: e.appId, name: e.resourceId }} className="text-link truncate text-muted-foreground">
        {e.resourceId}
      </Link>
    );
  }
  if (e.resourceType === "channel") {
    return <Link to="/apps/$app/channels/$channel" params={{ app: e.appId, channel: e.resourceId }} className="text-link truncate text-muted-foreground">{channelName(channelOf(e.resourceId))}</Link>;
  }
  if (e.resourceType === "app" || e.resourceType === "key") {
    return <Link to="/apps/$app/settings" params={{ app: e.appId }} className="text-link truncate text-muted-foreground">{t("nav.pages.settings")}</Link>;
  }
  return (
    <Link to="/apps/$app/notifications/$id" params={{ app: e.appId, id: e.resourceId }} className="text-link min-w-0 text-muted-foreground">
      <Clip max="max-w-32 2xl:max-w-56" className="font-mono text-xs">{e.resourceId}</Clip>
    </Link>
  );
}

// Details lists what is recorded besides, such as the version published.
function Details({ event: e }: { event: AuditEvent }) {
  const { t, i18n } = useTranslation();
  const known = Object.entries(e.attributes ?? {}).filter(([k, v]) => v !== "" && !hidden.has(k) && !(k === "previous" && v === "0"));
  return (
    <span className="flex min-w-0 flex-col gap-0.5 text-xs text-muted-foreground">
      {known.length > 0 && (
        <span className="flex flex-wrap gap-x-3 gap-y-0.5">
          {known.map(([k, v]) => (
            <span key={k} className="inline-flex max-w-full items-center gap-1">
              <span className="shrink-0">{i18n.exists(`audit.attributes.${k}`) ? t(`audit.attributes.${k}` as "audit.attributes.version") : k}</span>
              <span className="truncate text-foreground">{k === "channel" ? <ChannelName channel={`CHANNEL_${v.toUpperCase()}` as Channel} /> : v === "true" ? t("audit.yes") : v === "false" ? t("audit.no") : v}</span>
            </span>
          ))}
        </span>
      )}
      {e.reason && <Raw>{e.reason}</Raw>}
      {e.clientIp && <span className="font-mono">{e.clientIp}</span>}
      {known.length === 0 && !e.reason && !e.clientIp && "—"}
    </span>
  );
}

// IDs that say nothing the linked page does not.
const hidden = new Set(["delivery", "new_delivery", "request"]);
