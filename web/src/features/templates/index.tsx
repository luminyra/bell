import { zodResolver } from "@hookform/resolvers/zod";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi, Link } from "@tanstack/react-router";
import { Plus } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { DataTableColumnHeader } from "@/components/data-table/column-header";
import { DataTable } from "@/components/data-table/data-table";
import { columns } from "@/components/data-table/features";
import { ErrorAlert } from "@/components/error-alert";
import { FormDialog } from "@/components/form-dialog";
import { FormField } from "@/components/form-field";
import { ChannelIcon, useChannelName } from "@/components/labels";
import { PageHeader } from "@/components/page-header";
import { SelectDropdown } from "@/components/select-dropdown";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { When } from "@/components/when";
import { useSession } from "@/context/session";
import { api, type App, appPath, type Channel, channels, type Template, type TemplateContent } from "@/lib/api";
import { configuredQuery, templatesQuery, useApp } from "@/lib/queries";
import { required } from "@/lib/schemas";
import { blankTemplate, reachable } from "@/lib/template";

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
// database, and those of the configuration.
export function Templates() {
  const { t } = useTranslation();
  const { me } = useSession();
  const { app: id } = page.useParams();
  const app = useApp(id);
  const own = useQuery(templatesQuery(id));
  const configured = useQuery(configuredQuery);
  const channelName = useChannelName();
  const rows = new Map<string, Row>((configured.data ?? []).map((c) => [c.name, { name: c.name, content: c.content, configured: true }]));
  for (const x of own.data ?? []) rows.set(x.name, { name: x.name, content: x.liveVersion || !rows.has(x.name) ? x.content : rows.get(x.name)?.content, own: x, configured: rows.has(x.name) });
  const list = [...rows.values()].sort((a, b) => a.name.localeCompare(b.name));
  const col = columns<Row>();
  const cols = col.columns([
    col.accessor("name", {
      header: ({ column }) => <DataTableColumnHeader column={column} title={t("common.name")} />,
      cell: ({ getValue }) => (
        <Link to="/apps/$app/templates/$name" params={{ app: id, name: getValue() }} className="text-link font-medium break-all">
          {getValue()}
        </Link>
      ),
    }),
    col.accessor((r) => (r.own ? "database" : "configuration"), { id: "source", header: t("templates.wordedBy"), cell: ({ row: { original: r } }) => <Source row={r} /> }),
    col.accessor((r) => r.content?.category ?? "", { id: "category", header: ({ column }) => <DataTableColumnHeader column={column} title={t("fields.category")} />, meta: { className: "max-md:hidden" }, cell: ({ getValue }) => <span className="text-muted-foreground">{getValue() || "—"}</span> }),
    col.display({
      id: "channels",
      header: t("fields.channels"),
      cell: ({ row: { original: r } }) => (
        <span className="flex flex-wrap gap-2">
          {reachable(r.content ?? {}).map((ch) => (
            <span key={ch} title={channelName(ch)}>
              <ChannelIcon channel={ch} />
              <span className="sr-only">{channelName(ch)}</span>
            </span>
          ))}
        </span>
      ),
    }),
    col.accessor((r) => r.own?.updateTime ?? "", { id: "updated", header: ({ column }) => <DataTableColumnHeader column={column} title={t("templates.updated")} />, meta: { align: "right" }, cell: ({ getValue }) => <When value={getValue()} ago /> }),
  ]);
  const error = own.error ?? configured.error;
  return (
    <>
      <PageHeader title={t("nav.pages.templates")} description={t("templates.description")} actions={me.admin && app && <Create app={app} />} />
      <ErrorAlert error={error} className="mb-4" />
      <Card className="py-0">{!error && <DataTable key={id} columns={cols} rowId={(r) => r.name} data={list} loading={own.isPending || configured.isPending} search={t("common.search")} empty={t("templates.none")} />}</Card>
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
