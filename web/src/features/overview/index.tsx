import { DataTable } from "@luminyra/console/data-table/data-table";
import { columns } from "@luminyra/console/lib/table";
import { Count, Counts, moreLink, overviewColumns, Picture, Todo, Todos } from "@luminyra/console/overview";
import { PageHeader } from "@luminyra/console/page-header";
import { List, ListItem, Section } from "@luminyra/console/section";
import { Segmented } from "@luminyra/console/segmented";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi, Link } from "@tanstack/react-router";
import { cn } from "cn";
import { useTranslation } from "react-i18next";

import { AppMark } from "@/components/app-mark";
import { ChannelIcon, ChannelName, useChannelName, useReason } from "@/components/labels";
import { Pick } from "@/components/pick";
import type { ChannelCount } from "@/lib/api";
import { count, int, toDay } from "@/lib/format";
import { appsQuery, overviewQuery } from "@/lib/queries";

const page = getRouteApi("/");

const spans = { "24": 24, "168": 168, "720": 720 } as const;
const ends = ["sent", "failed", "pending", "notSent"] as const;

// Overview is how deliveries went lately, for every app or one: the figures
// in a line, what went wrong, and how each channel did.
export function Overview() {
  const { t } = useTranslation();
  const search = page.useSearch();
  const { app = "", hours = 24 } = search;
  const navigate = page.useNavigate();
  const apps = useQuery(appsQuery);
  const q = useQuery({ ...overviewQuery(app, hours), refetchInterval: 60_000 });
  const reason = useReason();
  const channelName = useChannelName();
  const nameOf = (id: string) => apps.data?.find((a) => a.appId === id)?.name ?? id;
  const channels = q.data?.channels ?? [];
  const failures = q.data?.failures ?? [];
  const accepted = int(q.data?.accepted);
  const unplanned = int(q.data?.unplanned);
  const sum = (k: (typeof ends)[number]) => channels.reduce((n, c) => n + int(c[k]), 0);

  const col = columns<ChannelCount>();
  const cols = col.columns([
    col.accessor("channel", { header: t("fields.channel"), cell: ({ getValue }) => <ChannelName channel={getValue()} className="font-medium" /> }),
    col.display({ id: "bar", header: () => <span className="sr-only">{t("overview.share")}</span>, meta: { className: "max-sm:hidden sm:w-1/3" }, cell: ({ row }) => <Shares counts={row.original} /> }),
    ...ends.map((k) =>
      col.accessor((c) => int(c[k]), { id: k, header: t(`counts.${k}`), meta: { align: "right" }, cell: ({ getValue }) => <span className={cn(!getValue() && "text-muted-foreground", k === "failed" && getValue() > 0 && "font-medium text-destructive")}>{count(getValue())}</span> }),
    ),
  ]);
  return (
    <>
      <PageHeader
        title={t("nav.pages.overview")}
        description={<Counts>{q.data && ends.map((k) => <Count key={k} label={t(`counts.${k}`)} tone={k === "failed" && sum(k) > 0 ? "bad" : undefined}>{count(sum(k))}</Count>)}</Counts>}
        actions={
          <>
            {(apps.data?.length ?? 0) > 1 && <Pick className="w-44" label={t("fields.app")} all={t("audit.anyApp")} items={apps.data!.map((a) => ({ value: a.appId, label: a.name }))} value={app || undefined} onChange={(app) => void navigate({ to: "/", search: { ...search, app }, replace: true })} />}
            <Segmented
              label={t("overview.span")}
              value={String(hours) as keyof typeof spans}
              onChange={(v) => void navigate({ to: "/", search: { ...search, hours: v === "24" ? undefined : spans[v] }, replace: true })}
              items={(Object.keys(spans) as (keyof typeof spans)[]).map((value) => ({ value, label: t(`overview.spans.${value}`) }))}
            />
          </>
        }
      />
      <div className={overviewColumns}>
        <div>
          <Todos title={t("overview.wrong")} count={failures.length + Number(accepted > 0) + Number(unplanned > 0)} done={t("overview.nothingWrong")} loading={q.isPending} error={q.error}>
            {unplanned > 0 && <Todo tone="bad" title={t("overview.unplannedTitle", { count: unplanned })}>{t("overview.unplanned")}</Todo>}
            {accepted > 0 && <Todo title={t("overview.acceptedTitle", { count: accepted })}>{t("overview.accepted")}</Todo>}
            {failures.map((f) => (
              <Todo
                key={`${f.appId} ${f.channel} ${f.reason}`}
                tone="bad"
                icon={<ChannelIcon channel={f.channel} className="text-inherit" />}
                title={f.reason ? reason(f.reason) : t("overview.noReason")}
                action={
                  <Link to="/apps/$app/notifications" params={{ app: f.appId }} search={{ channel: f.channel, delivery: "FAILED", from: q.data && toDay(new Date(q.data.since)) }} className={moreLink}>
                    {t("overview.failedOf", { count: int(f.count), value: count(int(f.count)) })}
                  </Link>
                }
              >
                {app ? channelName(f.channel) : `${channelName(f.channel)} · ${nameOf(f.appId)}`}
              </Todo>
            ))}
          </Todos>
          {!q.error && (
            <Section flush title={t("overview.byChannel")} description={t("overview.byChannelHint")}>
              <DataTable columns={cols} rowId={(c) => c.channel} data={channels} loading={q.isPending} empty={t("overview.none")} />
            </Section>
          )}
        </div>
        <div>
          <Section flush title={t("nav.apps")}>
            <div>
              <div className="flex items-center gap-4 border-b px-4 py-4 sm:px-5">
                <Picture />
                <p className="text-xs text-pretty text-muted-foreground">{t("overview.appsHint")}</p>
              </div>
              <List loading={apps.isPending}>
                {apps.data?.map((a) => (
                  <ListItem key={a.appId} className="justify-start">
                    <AppMark app={a} size="sm" />
                    <Link to="/apps/$app/notifications" params={{ app: a.appId }} className="text-link truncate font-medium">{a.name}</Link>
                  </ListItem>
                ))}
              </List>
            </div>
          </Section>
        </div>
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
