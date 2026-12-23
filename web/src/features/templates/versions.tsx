import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { columns } from "@luminyra/console/lib/table";
import { Section } from "@luminyra/console/section";
import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { Badge } from "@luminyra/console/ui/badge";
import { Button } from "@luminyra/console/ui/button";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { When } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { GitCompare, History, Undo2 } from "lucide-react";
import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";

import { DiffView } from "@/components/diff-view";
import { useSession } from "@/context/session";
import { api, type App, type ConfiguredTemplate, type Template, templatePath, type TemplateVersion } from "@/lib/api";
import { usePages, versionQuery, versionsQuery } from "@/lib/queries";
import { render } from "@/lib/template";

const draft = "draft";
const configuration = "configuration";

// Versions lists what was published, compares any two of it, the draft and
// the configuration's, and makes another version live.
export function Versions({ app, template, live, configured }: { app: App; template: Template; live: number; configured?: ConfiguredTemplate }) {
  const { t } = useTranslation();
  const { me } = useSession();
  const { name } = template;
  const list = usePages(versionsQuery(app.appId, name));
  const versions = list.cursor.pages.flat();
  const [pair, setPair] = useState<[string, string]>();
  // Nothing picked compares what is live with the draft.
  const [from, to] = pair ?? [live ? String(live) : configured ? configuration : draft, draft];
  const [target, setTarget] = useState<number>();
  const a = useContent(app, template, configured, from);
  const b = useContent(app, template, configured, to);
  const options = [{ value: draft, label: t("templates.draft") }, ...versions.map((v) => ({ value: String(v.version), label: `v${v.version}`, detail: v.version === live ? t("versions.live") : undefined })), ...(configured ? [{ value: configuration, label: t("templates.configured") }] : [])];
  const col = columns<TemplateVersion>();
  const cols = col.columns([
    col.accessor("version", { header: t("fields.version"), cell: ({ row: { original: v } }) => <span className="flex items-center gap-2 font-medium">v{v.version}{v.version === live && <Badge variant="success">{t("versions.live")}</Badge>}</span> }),
    col.accessor("createTime", { header: t("versions.published"), cell: ({ getValue }) => <When value={getValue()} /> }),
    col.display({
      id: "actions",
      header: () => <span className="sr-only">{t("common.actions")}</span>,
      meta: { align: "right" },
      cell: ({ row: { original: v } }) => (
        <span className="inline-flex gap-1">
          <Button size="sm" variant="ghost" onClick={() => setPair([String(v.version), draft])}>
            <GitCompare />
            <span className="max-sm:sr-only">{t("versions.compare")}</span>
          </Button>
          {me.admin && v.version !== live && (
            <Button size="sm" variant="ghost" onClick={() => setTarget(v.version)}>
              <History />
              <span className="max-sm:sr-only">{t("versions.rollback")}</span>
            </Button>
          )}
        </span>
      ),
    }),
  ]);
  return (
    <div className="grid items-start gap-5 2xl:grid-cols-2">
      <Section
        flush
        title={t("templates.versions")}
        description={t("versions.hint")}
        action={
          me.admin && live > 0 && (
            <Button size="sm" variant="outline" onClick={() => setTarget(0)}>
              <Undo2 />
              {t("versions.withdraw")}
            </Button>
          )
        }
      >
        <ErrorAlert error={list.error} className="mx-6 mb-6 w-auto" />
        {!list.error && <DataTable columns={cols} rowId={(v) => String(v.version)} cursor={list.cursor} loading={list.loading} empty={t("versions.none")} />}
      </Section>
      <Section title={t("versions.differences")} description={t("versions.differencesHint")}>
        <div className="grid grid-cols-2 gap-2">
          <SelectDropdown aria-label={t("versions.from")} value={from} onChange={(v) => setPair([v, to])} items={options} />
          <SelectDropdown aria-label={t("versions.to")} value={to} onChange={(v) => setPair([from, v])} items={options} />
        </div>
        <ErrorAlert error={a.error ?? b.error} />
        {a.lines && b.lines ? <DiffView before={a.lines} after={b.lines} /> : !a.error && !b.error && <Skeleton className="h-40" />}
      </Section>
      {target !== undefined && <Rollback key={target} app={app} template={template} live={live} configured={configured} target={target} onClose={() => setTarget(undefined)} />}
    </div>
  );
}

// useContent reads one side of a comparison as lines.
function useContent(app: App, template: Template, configured: ConfiguredTemplate | undefined, which: string): { lines?: string[]; error: Error | null } {
  const q = useQuery(versionQuery(app.appId, template.name, Number(which) || 0));
  const content = which === draft ? template.content : which === configuration ? configured?.content : q.data?.content;
  const waiting = which !== draft && which !== configuration && !q.data;
  const lines = useMemo(() => (waiting ? undefined : render(content, app.defaultLocale)), [waiting, content, app.defaultLocale]);
  return { lines, error: q.error };
}

// Rollback makes a version live again, or none, after showing what changes
// for the app's users.
function Rollback({ app, template, live, configured, target, onClose }: { app: App; template: Template; live: number; configured?: ConfiguredTemplate; target: number; onClose: () => void }) {
  const { t } = useTranslation();
  const from = live ? String(live) : configuration;
  const a = useContent(app, template, configured, from);
  const b = useContent(app, template, configured, target ? String(target) : configuration);
  const stops = !target && !configured;
  return (
    <ConfirmDialog
      open
      onOpenChange={(open) => !open && onClose()}
      title={target ? t("versions.rollbackTitle", { version: target }) : t("versions.withdrawTitle")}
      description={t(target ? "versions.rollbackConfirm" : stops ? "versions.withdrawStops" : "versions.withdrawConfirm", { app: app.name, version: target })}
      confirmLabel={target ? t("versions.rollback") : t("versions.withdraw")}
      done={t(target ? "versions.rolledBack" : "versions.withdrawn", { version: target })}
      onConfirm={() => api.post(templatePath(app.appId, template.name, ":rollback"), { version: target })}
    >
      <ErrorAlert error={a.error ?? b.error} />
      {!stops && (a.lines && b.lines ? <DiffView before={a.lines} after={b.lines} /> : <Skeleton className="h-32" />)}
    </ConfirmDialog>
  );
}
