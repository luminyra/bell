import { DocumentTitle } from "@luminyra/console/console";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { columns } from "@luminyra/console/lib/table";
import { Section } from "@luminyra/console/section";
import { Segmented } from "@luminyra/console/segmented";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi, Link } from "@tanstack/react-router";
import { cn } from "cn";
import { TriangleAlert } from "lucide-react";
import { useTranslation } from "react-i18next";

import { ChannelName, useReason } from "@/components/labels";
import { Pick } from "@/components/pick";
import type { ChannelCount, Overview as Counts } from "@/lib/api";
import { count, int, toDay } from "@/lib/format";
import { appsQuery, overviewQuery } from "@/lib/queries";

const page = getRouteApi("/");

const spans = { "24": 24, "168": 168, "720": 720 } as const;

// Overview is how deliveries went lately, for every app or one.
export function Overview() {
  const { t } = useTranslation();
  const search = page.useSearch();
  const { app = "", hours = 24 } = search;
  const navigate = page.useNavigate();
  const apps = useQuery(appsQuery).data ?? [];
  const q = useQuery({ ...overviewQuery(app, hours), refetchInterval: 60_000 });
  const reason = useReason();
  const nameOf = (id: string) => apps.find((a) => a.appId === id)?.name ?? id;
  const channels = q.data?.channels ?? [];
  const sum = (pick: (c: ChannelCount) => string | undefined) => channels.reduce((n, c) => n + int(pick(c)), 0);
  const accepted = int(q.data?.accepted);
  const unplanned = int(q.data?.unplanned);

  const col = columns<ChannelCount>();
  const cols = col.columns([
    col.accessor("channel", { header: t("fields.channel"), cell: ({ getValue }) => <ChannelName channel={getValue()} className="font-medium" /> }),
    col.display({ id: "bar", header: () => <span className="sr-only">{t("overview.share")}</span>, meta: { className: "max-sm:hidden sm:w-2/5" }, cell: ({ row }) => <Shares counts={row.original} /> }),
    ...(["sent", "failed", "pending", "notSent"] as const).map((k) =>
      col.accessor((c) => int(c[k]), { id: k, header: t(`counts.${k}`), meta: { align: "right" }, cell: ({ getValue }) => <span className={cn(!getValue() && "text-muted-foreground", k === "failed" && getValue() > 0 && "font-medium text-destructive")}>{count(getValue())}</span> }),
    ),
  ]);
  const failed = columns<NonNullable<Counts["failures"]>[number]>();
  const failures = failed.columns([
    failed.accessor("reason", {
      header: t("fields.reason"),
      cell: ({ row: { original: f } }) => (
        <Link to="/apps/$app/notifications" params={{ app: f.appId }} search={{ channel: f.channel, delivery: "FAILED", from: q.data ? toDay(new Date(q.data.since)) : undefined }} className="text-link font-medium">
          {f.reason ? reason(f.reason) : t("overview.noReason")}
        </Link>
      ),
    }),
    failed.accessor("channel", { header: t("fields.channel"), cell: ({ getValue }) => <ChannelName channel={getValue()} /> }),
    ...(app ? [] : [failed.accessor("appId", { header: t("fields.app"), cell: ({ getValue }) => <span className="text-muted-foreground">{nameOf(getValue())}</span> })]),
    failed.accessor((f) => int(f.count), { id: "count", header: t("counts.failed"), meta: { align: "right" }, cell: ({ getValue }) => count(getValue()) }),
  ]);
  return (
    <>
      <section className="ticket mb-6 grid overflow-hidden rounded-3xl bg-ticket [--notch:12px] [--stub:calc(100%-26rem)] max-lg:mask-none lg:grid-cols-[1fr_26rem]">
        <DocumentTitle>{t("nav.pages.overview")}</DocumentTitle>
        <div className="flex min-w-0 flex-col justify-between gap-8 p-5 sm:p-8">
          <div>
            <h1 className="text-title">{t("nav.pages.overview")}</h1>
            <p className="mt-1 text-pretty text-muted-foreground">{t("overview.description")}</p>
            <div className="mt-5 flex flex-wrap items-center gap-2">
            {apps.length > 1 && <Pick className="w-44" label={t("fields.app")} all={t("audit.anyApp")} items={apps.map((a) => ({ value: a.appId, label: a.name }))} value={app || undefined} onChange={(app) => void navigate({ to: "/", search: { ...search, app }, replace: true })} />}
            <Segmented
              label={t("overview.span")}
              value={String(hours) as keyof typeof spans}
              onChange={(v) => void navigate({ to: "/", search: { ...search, hours: v === "24" ? undefined : spans[v] }, replace: true })}
              items={(Object.keys(spans) as (keyof typeof spans)[]).map((value) => ({ value, label: t(`overview.spans.${value}`) }))}
            />
            </div>
          </div>
          <dl className="grid grid-cols-2 gap-x-6 gap-y-5 border-t border-ticket-line pt-5 sm:grid-cols-4">
            {(["sent", "failed", "pending", "notSent"] as const).map((k) => (
              <div key={k}>
                <dt className="flex items-center gap-2 text-sm text-muted-foreground">
                  <span className={cn("size-2 rounded-full", fills[k])} aria-hidden="true" />
                  {t(`counts.${k}`)}
                </dt>
                <dd className="mt-1.5 text-3xl font-semibold tabular-nums">{q.data ? count(sum((c) => c[k])) : q.error ? "—" : <Skeleton className="h-9 w-16 bg-ticket-line/60" />}</dd>
              </div>
            ))}
          </dl>
        </div>
        <div className="drawing hidden items-center border-l-2 border-dashed border-background lg:grid">
          <img src={`${import.meta.env.BASE_URL}cover.webp`} alt="" width={640} height={480} className="w-full" />
        </div>
      </section>
      <ErrorAlert error={q.error} className="mb-4" />
      {(accepted > 0 || unplanned > 0) && (
        <p className="mb-6 flex items-start gap-3 rounded-2xl border bg-card px-5 py-4 text-sm">
          <TriangleAlert className={cn("mt-0.5 size-4 shrink-0", unplanned ? "text-destructive" : "text-warning")} aria-hidden="true" />
          <span className="flex flex-col gap-1">
            {accepted > 0 && <span>{t("overview.accepted", { count: accepted })}</span>}
            {unplanned > 0 && <span>{t("overview.unplanned", { count: unplanned })}</span>}
          </span>
        </p>
      )}
      <div className="flex flex-col gap-6">
        <Section flush title={t("overview.byChannel")} description={t("overview.byChannelHint")}>
          {!q.error && <DataTable columns={cols} rowId={(c) => c.channel} data={channels} loading={q.isPending} empty={t("overview.none")} />}
        </Section>
        <Section flush title={t("overview.failures")} description={t("overview.failuresHint")}>
          {!q.error && <DataTable columns={failures} rowId={(f) => `${f.appId} ${f.channel} ${f.reason}`} data={q.data?.failures ?? []} loading={q.isPending} empty={t("overview.noFailures")} />}
        </Section>
      </div>
    </>
  );
}

const fills = { sent: "bg-success", failed: "bg-destructive", pending: "bg-warning", notSent: "bg-muted-foreground/40" } as const;

// Shares draws how a channel's deliveries ended as parts of one bar; the
// numbers stand beside it.
function Shares({ counts }: { counts: ChannelCount }) {
  const parts = (["sent", "pending", "failed", "notSent"] as const).map((k) => [k, int(counts[k])] as const).filter(([, n]) => n > 0);
  return (
    <span className="flex h-2 gap-0.5 overflow-hidden rounded-full bg-muted" aria-hidden="true">
      {parts.map(([k, n]) => (
        <span key={k} className={cn("min-w-1", fills[k])} style={{ flexGrow: n }} />
      ))}
    </span>
  );
}
