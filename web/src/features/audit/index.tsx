import { StatusPill, type Tone } from "@luminyra/console/cells";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { EntityIcon } from "@luminyra/console/entity-icon";
import { columns } from "@luminyra/console/lib/table";
import { PageHeader } from "@luminyra/console/page-header";
import { Button } from "@luminyra/console/ui/button";
import { Card } from "@luminyra/console/ui/card";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@luminyra/console/ui/input-group";
import { Clip, When } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi, Link } from "@tanstack/react-router";
import { FilePlus2, FlaskConical, History, type LucideIcon, Pencil, RotateCw, Search, Undo2, Upload } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { DateRangePicker } from "@luminyra/console/date-picker";
import { ChannelName } from "@/components/labels";
import { Pick } from "@/components/pick";
import { Raw } from "@/components/raw";
import { useSession } from "@/context/session";
import type { AuditEvent, Channel } from "@/lib/api";
import { active, type AuditFilter } from "@/lib/filters";
import { toDay } from "@/lib/format";
import { appsQuery, auditQuery, usePages } from "@/lib/queries";

const page = getRouteApi("/audit");

const actions = ["template.create", "template.update", "template.publish", "template.rollback", "template.test", "delivery.resend"] as const;
const outcomes: Record<string, Tone> = { success: "ok", failed: "bad", pending: "info" };

// Audit lists who changed what, the newest first.
export function Audit() {
  const { t } = useTranslation();
  const { me } = useSession();
  const filter = page.useSearch();
  const navigate = page.useNavigate();
  const apps = useQuery(appsQuery).data ?? [];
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
          <span className="text-xs text-muted-foreground">{e.actorKind === "user" ? (e.actorId === me.userId ? t("audit.you") : t("audit.operator")) : t("audit.service")}</span>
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
        <div className="grid gap-2 p-4 sm:grid-cols-2 sm:px-6 lg:grid-cols-[1fr_1fr_1.4fr_1.4fr_auto]">
          <Pick label={t("fields.app")} all={t("audit.anyApp")} items={apps.map((a) => ({ value: a.appId, label: a.name }))} value={filter.app} onChange={(app) => set({ app })} />
          <Pick label={t("audit.action")} all={t("audit.anyAction")} items={actions.map((value) => ({ value, label: actionName(value, t) }))} value={actions.find((a) => a === filter.action)} onChange={(action) => set({ action })} />
          <Actor key={filter.actor ?? ""} value={filter.actor ?? ""} onFind={(actor) => set({ actor: actor || undefined })} />
          <DateRangePicker clearable aria-label={t("filters.dates")} placeholder={t("filters.anyDate")} max={toDay(new Date())} from={filter.from} to={filter.to} onChange={(from, to) => set({ from, to })} />
          <Button variant="ghost" className="sm:justify-self-start" disabled={!active(filter)} onClick={() => void navigate({ to: "/audit", search: {}, replace: true })}>
            {t("common.clear")}
          </Button>
        </div>
        {filter.resource && <p className="px-4 pb-4 text-sm text-muted-foreground sm:px-6">{t("audit.onlyResource", { name: filter.resource })}</p>}
        <DataTable error={list.error} key={JSON.stringify(filter)} columns={cols} rowId={(e) => e.id} cursor={list.cursor} loading={list.loading} empty={active(filter) ? t("common.noMatches") : t("audit.none")} />
      </Card>
    </>
  );
}

type T = ReturnType<typeof useTranslation>["t"];

// actionName words an action; one that the console does not know shows as
// it is.
function actionName(action: string, t: T): string {
  return (actions as readonly string[]).includes(action) ? t(`audit.actions.${action.replace(".", "_") as "template_create"}`) : action;
}

const marks: Record<string, LucideIcon> = { "template.create": FilePlus2, "template.update": Pencil, "template.publish": Upload, "template.rollback": Undo2, "template.test": FlaskConical, "delivery.resend": RotateCw };

function ActionTile({ action }: { action: string }) {
  const Icon = marks[action] ?? History;
  return <EntityIcon kind="template" mark={<Icon />} />;
}

function Actor({ value, onFind }: { value: string; onFind: (id: string) => void }) {
  const { t } = useTranslation();
  const [text, setText] = useState(value);
  return (
    <form role="search" onSubmit={(e) => { e.preventDefault(); onFind(text.trim()); }}>
      <InputGroup>
        <InputGroupAddon>
          <Search />
        </InputGroupAddon>
        <InputGroupInput type="search" aria-label={t("audit.findActor")} placeholder={t("audit.findActor")} value={text} onChange={(e) => setText(e.target.value)} onBlur={() => text.trim() !== value && onFind(text.trim())} />
      </InputGroup>
    </form>
  );
}

function Resource({ event: e }: { event: AuditEvent }) {
  if (!e.appId) return <Clip className="text-xs text-muted-foreground">{e.resourceId}</Clip>;
  if (e.resourceType === "template") {
    return (
      <Link to="/apps/$app/templates/$name" params={{ app: e.appId, name: e.resourceId }} className="text-link truncate text-muted-foreground">
        {e.resourceId}
      </Link>
    );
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
              <span className="truncate text-foreground">{k === "channel" ? <ChannelName channel={`CHANNEL_${v.toUpperCase()}` as Channel} /> : v}</span>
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
