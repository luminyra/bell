import { zodResolver } from "@hookform/resolvers/zod";
import { DataTableColumnHeader } from "@luminyra/console/data-table/column-header";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { columns } from "@luminyra/console/lib/table";
import { PageHeader } from "@luminyra/console/page-header";
import { Figure, Figures } from "@luminyra/console/section";
import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { Badge } from "@luminyra/console/ui/badge";
import { Button } from "@luminyra/console/ui/button";
import { Card } from "@luminyra/console/ui/card";
import { Input } from "@luminyra/console/ui/input";
import { When } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi, Link } from "@tanstack/react-router";
import { cn } from "cn";
import { CircleCheck, FilePen, FileText, Plus, TriangleAlert } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { ChannelIcon, ChannelTile, TemplateTile, useChannelName, useEvent } from "@/components/labels";
import { useSession } from "@/context/session";
import { useApp } from "@/hooks/use-apps";
import { api, type App, appPath, type Channel, channels, type Template, type TemplateContent } from "@/lib/api";
import { configuredQuery, templatesQuery } from "@/lib/queries";
import { required } from "@/lib/schemas";
import { blankTemplate, reachable } from "@/lib/template";

import { useUnready } from "./way";

const page = getRouteApi("/apps/$app/templates");

interface Row {
  name: string;
  content?: TemplateContent;
  // own is the app's template in the database, configured whether the
  // configuration has one of the name.
  own?: Template;
  configured: boolean;
}

// Templates lists what words an app's notifications: its templates in the
// database, and those that come with bell.
export function Templates() {
  const { t } = useTranslation();
  const { me } = useSession();
  const { app: id } = page.useParams();
  const app = useApp(id);
  const own = useQuery(templatesQuery(id));
  const configured = useQuery(configuredQuery);
  const channelName = useChannelName();
  const event = useEvent();
  const unready = useUnready(id);
  const rows = new Map<string, Row>((configured.data ?? []).map((c) => [c.name, { name: c.name, content: c.content, configured: true }]));
  for (const x of own.data ?? []) rows.set(x.name, { name: x.name, content: x.liveVersion || !rows.has(x.name) ? x.content : rows.get(x.name)?.content, own: x, configured: rows.has(x.name) });
  const list = [...rows.values()].sort((a, b) => a.name.localeCompare(b.name));
  // Not used by bell: a draft that never went live and covers nothing.
  const idle = list.filter((r) => r.own && !r.own.liveVersion && !r.configured).length;
  const partly = list.filter((r) => reachable(r.content ?? {}).some(unready)).length;
  const col = columns<Row>();
  const cols = col.columns([
    col.accessor("name", {
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.name")} />,
      cell: ({ getValue }) => (
        <span className="flex min-w-0 items-center gap-2.5">
          <TemplateTile name={getValue()} />
          <span className="flex min-w-0 flex-col">
            <Link to="/apps/$app/templates/$name" params={{ app: id, name: getValue() }} className="text-link font-medium break-all">
              {getValue()}
            </Link>
            <span className="truncate text-xs text-muted-foreground">{event(getValue()) || t("templates.byApp")}</span>
          </span>
        </span>
      ),
    }),
    col.accessor((r) => (r.own ? "database" : "configuration"), { id: "source", header: t("templates.wordedBy"), cell: ({ row: { original: r } }) => <Source row={r} /> }),
    col.accessor((r) => r.content?.category ?? "", { id: "category", header: ({ column }) => <DataTableColumnHeader column={column} title={t("fields.category")} />, meta: { className: "max-md:hidden" }, cell: ({ getValue }) => <span className="text-muted-foreground">{getValue() || "—"}</span> }),
    col.display({
      id: "channels",
      header: t("fields.channels"),
      cell: ({ row: { original: r } }) => (
        <span className="flex flex-wrap items-center gap-1.5">
          {reachable(r.content ?? {}).map((ch) => (
            <span key={ch} title={unready(ch) ? t("templates.offTitle", { channel: channelName(ch) }) : channelName(ch)} className={cn("rounded-md", unready(ch) && "outline-1 outline-warning outline-dashed")}>
              <ChannelTile channel={ch} off={unready(ch)} />
              <span className="sr-only">{unready(ch) ? t("templates.offTitle", { channel: channelName(ch) }) : channelName(ch)}</span>
            </span>
          ))}
          {reachable(r.content ?? {}).some(unready) && <Badge variant="warning">{t("templates.partly")}</Badge>}
        </span>
      ),
    }),
    col.accessor((r) => r.own?.updateTime ?? "", { id: "updated", header: ({ column }) => <DataTableColumnHeader column={column} title={t("templates.updated")} />, meta: { align: "right" }, cell: ({ getValue }) => <When value={getValue()} ago /> }),
  ]);
  const error = own.error ?? configured.error;
  return (
    <>
      <PageHeader title={t("nav.pages.templates")} description={t(app?.operators ? "templates.operators" : "templates.description")} actions={me.admin && app && !app.operators && <Create app={app} />} />
      {list.length > 0 && !own.isPending && (
        <Figures className="mb-5">
          <Figure icon={FileText} label={t("nav.pages.templates")} value={list.length} sub={t("templates.figures.configured", { count: list.filter((r) => !r.own?.liveVersion && r.configured).length })} />
          <Figure icon={CircleCheck} label={t("templates.figures.live")} value={list.filter((r) => r.own?.liveVersion).length} sub={t("templates.figures.liveNote")} />
          <Figure icon={FilePen} label={t("templates.figures.unused")} value={idle} sub={t(idle ? "templates.figures.unusedNote" : "templates.figures.allUsed")} />
          <Figure icon={TriangleAlert} label={t("templates.partly")} value={partly} tone={partly ? "alert" : undefined} sub={t(partly ? "templates.figures.partlyNote" : "templates.figures.allReady")} />
        </Figures>
      )}
      <Card className="py-0"><DataTable error={error} key={id} columns={cols} rowId={(r) => r.name} data={list} loading={own.isPending || configured.isPending} search={t("common.search")} empty={t("templates.none")} /></Card>
    </>
  );
}

function Source({ row: { own, configured } }: { row: Row }) {
  const { t } = useTranslation();
  return (
    <span className="flex flex-wrap items-center gap-2">
      {own?.liveVersion ? <Badge variant="success">{t("templates.live", { version: own.liveVersion })}</Badge> : configured ? <span className="text-muted-foreground">{t("templates.configured")}</span> : <Badge variant="warning">{t("templates.nothing")}</Badge>}
      {own && !own.liveVersion && <Badge variant="outline">{t("templates.draft")}</Badge>}
    </span>
  );
}

function Create({ app }: { app: App }) {
  const { t } = useTranslation();
  const navigate = page.useNavigate();
  const channelName = useChannelName();
  const [open, setOpen] = useState(false);
  const blank = { name: "", category: app.categories?.[0]?.name ?? "", channel: "CHANNEL_EMAIL" as Channel };
  const form = useForm({ resolver: zodResolver(z.object({ name: required, category: required, channel: z.enum(channels) })), defaultValues: blank });
  return (
    <FormDialog
      form={form}
      trigger={<Button><Plus />{t("templates.create")}</Button>}
      open={open}
      onOpenChange={(next) => {
        if (next) form.reset(blank);
        setOpen(next);
      }}
      title={t("templates.create")}
      description={t("templates.createHint")}
      submitLabel={t("common.create")}
      done={null}
      onSubmit={async (v) => {
        const made = await api.post<Template>(appPath(app.appId, "/templates"), { name: v.name, content: blankTemplate(v.category, v.channel) });
        void navigate({ to: "/apps/$app/templates/$name", params: { app: app.appId, name: made.name } });
      }}
    >
      <FormField control={form.control} name="name" label={t("common.name")} description={t("templates.nameHint")}>
        {(field) => <Input {...field} autoComplete="off" spellCheck={false} placeholder="order.shipped" />}
      </FormField>
      <FormField control={form.control} name="category" label={t("fields.category")} description={t("templates.categoryHint")}>
        {(field) => <SelectDropdown id={field.id} value={field.value} onChange={field.onChange} aria-invalid={field["aria-invalid"]} items={(app.categories ?? []).map((c) => ({ value: c.name, label: c.name, detail: c.required ? t("templates.required") : undefined }))} />}
      </FormField>
      <FormField control={form.control} name="channel" label={t("fields.channel")} description={t("templates.channelHint")}>
        {(field) => <SelectDropdown id={field.id} value={field.value} onChange={field.onChange} items={channels.map((c) => ({ value: c, label: channelName(c), icon: <ChannelIcon channel={c} /> }))} />}
      </FormField>
    </FormDialog>
  );
}
