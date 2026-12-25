import { AppMark } from "@luminyra/console/app-mark";
import { BarList } from "@luminyra/console/charts/bar-list";
import { Metric } from "@luminyra/console/charts/metric";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { FlowEmpty } from "@luminyra/console/flow-empty";
import { columns } from "@luminyra/console/lib/table";
import { moreLink, overviewColumns, Picture, Todo, Todos } from "@luminyra/console/overview";
import { PageHeader } from "@luminyra/console/page-header";
import { Figures, List, ListItem, Section } from "@luminyra/console/section";
import { Segmented } from "@luminyra/console/segmented";
import { Button } from "@luminyra/console/ui/button";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { useQueries, useQuery } from "@tanstack/react-query";
import { getRouteApi, Link } from "@tanstack/react-router";
import { cn } from "cn";
import { ArrowRight, BellPlus, CircleAlert, CircleCheckBig, Clock, Mail, Plus, Send } from "lucide-react";
import { lazy, Suspense, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";

import { channelColor, ChannelName, ChannelTile, useChannelName, useReason } from "@/components/labels";
import { Pick } from "@/components/pick";
import { useSession } from "@/context/session";
import { markOf, useApps } from "@/hooks/use-apps";
import type { ChannelCount } from "@/lib/api";
import { ways } from "@/lib/flow";
import { count, int, share, slotTime, time, toDay } from "@/lib/format";
import { channelsQuery, overviewQuery, recentQuery } from "@/lib/queries";
import { minus, rate, type Slot, slots, slotsOf, sums } from "@/lib/spans";

import { FlowView } from "./flow-view";

const Trend = lazy(() => import("./trend").then((m) => ({ default: m.Trend })));

const AddApp = lazy(() => import("@/features/app-settings/add-app").then((m) => ({ default: m.AddApp })));

const page = getRouteApi("/");

const spans = { "24": 24, "168": 168, "720": 720 } as const;
const ends = ["sent", "failed", "pending", "notSent"] as const;
// The furthest back that bell counts, in hours.
const furthest = 720;
// What has passed changes little: only the range itself is read anew.
const slow = { staleTime: 5 * 60_000 };

// Overview answers, for every app or one: how much was sent, how much of it
// failed and why, and what waits; what needs doing; then where notifications
// went, over the page's whole width, and how that changed. Every block reads for
// itself, so that one that cannot be read leaves the others standing.
export function Overview() {
  const { t } = useTranslation();
  const search = page.useSearch();
  const { app = "", hours = 24 } = search;
  const navigate = page.useNavigate();
  const apps = useApps();
  const q = useQuery({ ...overviewQuery(app, hours), refetchInterval: 60_000 });
  const past = useQueries({ queries: slotsOf(hours).slice(0, -1).map((h) => ({ ...overviewQuery(app, h), ...slow })) });
  const series = q.data && past.every((p) => p.data) ? slots([...past.map((p) => p.data!), q.data]) : undefined;
  if (apps.data?.length === 0) return <NoApps />;
  const label = (since: string) => slotTime(since, hours > 24);
  return (
    <>
      <PageHeader
        title={t("nav.pages.overview")}
        description={q.data ? t("overview.since", { time: time(q.data.since) }) : t("overview.description")}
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
      <ErrorAlert error={q.error} className="mb-5" />
      <Headline app={app} hours={hours} series={series} label={label} />
      <div className="mb-5 flex flex-col gap-5">
        <Pending app={app} hours={hours} />
        <Flow app={app} hours={hours} />
      </div>
      <div className={overviewColumns}>
        <div>
          {!q.error && (q.isPending || series?.some((s) => s.sent + s.failed + s.pending + s.notSent)) && (
            <Section title={t("overview.trend")} description={t(`overview.trendHint.${hours as 24 | 168 | 720}`)}>
              <Suspense fallback={<Skeleton className="h-60" />}>{series ? <Trend slots={series} label={label} /> : <Skeleton className="h-60" />}</Suspense>
            </Section>
          )}
          {!q.error && <Channels app={app} hours={hours} />}
        </div>
        <div>
          <Failures app={app} hours={hours} />
          <Apps />
        </div>
      </div>
    </>
  );
}

// NoApps is a bell that was just installed: there is one thing to do.
function NoApps() {
  const { t } = useTranslation();
  const { me } = useSession();
  const [adding, setAdding] = useState(false);
  return (
    <>
      <PageHeader title={t("nav.pages.overview")} description={t("overview.description")} />
      <section aria-label={t("appSettings.none")} className="flex flex-col items-center gap-3 rounded-xl border bg-card px-4 py-16 text-center">
        <span className="grid size-12 place-items-center rounded-xl bg-brand-wash text-brand-ink" aria-hidden="true"><BellPlus className="size-6" /></span>
        <h2 className="text-section">{t("appSettings.none")}</h2>
        <p className="max-w-md text-sm text-pretty text-muted-foreground">{t(me.admin ? "appSettings.noneHint" : "appSettings.noneViewer")}</p>
        {me.admin && <Button className="mt-2" onClick={() => setAdding(true)}><Plus />{t("appSettings.add")}</Button>}
      </section>
      {adding && <Suspense><AddApp onClose={() => setAdding(false)} /></Suspense>}
    </>
  );
}

// Headline is the range in four figures: how it compares with as long before,
// as far back as bell counts, and how it went.
function Headline({ app, hours, series, label }: { app: string; hours: number; series?: Slot[]; label: (since: string) => string }) {
  const { t } = useTranslation();
  const q = useQuery(overviewQuery(app, hours));
  const compared = hours * 2 <= furthest;
  const longer = useQuery({ ...overviewQuery(app, hours * 2), ...slow, enabled: compared });
  if (q.error) return null;
  const now = sums(q.data);
  const before = q.data && longer.data ? minus(sums(longer.data), now) : undefined;
  const days = hours / 24;
  const waiting = now.pending + int(q.data?.accepted);
  const trend = (values: (s: Slot) => number, words: (s: Slot) => string) => series && { values: series.map(values), label: (i: number) => `${label(series[i].since)}  ${words(series[i])}` };
  return (
    <Figures className="mb-5">
      <Metric icon={Send} label={t("counts.sent")} value={count(now.sent)} loading={q.isPending} change={{ now: now.sent, before: before?.sent, good: "none", days }} trend={trend((s) => s.sent, (s) => count(s.sent))} />
      <Metric icon={CircleCheckBig} label={t("overview.rate")} value={share(rate(now))} loading={q.isPending} change={{ now: rate(now) ?? 0, before: rate(now) === undefined ? undefined : before && rate(before), good: "up", days, points: true }} trend={trend((s) => rate(s) ?? 0, (s) => share(rate(s)))} />
      <Metric icon={CircleAlert} label={t("counts.failed")} value={count(now.failed)} tone={now.failed > 0 ? "alert" : undefined} loading={q.isPending} change={{ now: now.failed, before: before?.failed, good: "down", days }} trend={trend((s) => s.failed, (s) => count(s.failed))} />
      <Metric icon={Clock} label={t("counts.pending")} value={count(waiting)} loading={q.isPending} trend={trend((s) => s.pending, (s) => count(s.pending))} />
    </Figures>
  );
}

// useEmailless are the apps, of those shown, whose email is not set up.
function useEmailless(app: string) {
  const apps = (useApps().data ?? []).filter((a) => !app || a.appId === app);
  const setups = useQueries({ queries: apps.map((a) => ({ ...channelsQuery(a.appId), ...slow })) });
  return apps.filter((_, i) => setups[i].data?.some((c) => c.channel === "CHANNEL_EMAIL" && c.setup !== "CHANNEL_SETUP_ON"));
}

// Pending is what needs doing: a channel that is not set up, and
// notifications that bell could not or did not yet plan.
function Pending({ app, hours }: { app: string; hours: number }) {
  const { t } = useTranslation();
  const q = useQuery(overviewQuery(app, hours));
  const emailless = useEmailless(app);
  const accepted = int(q.data?.accepted);
  const unplanned = int(q.data?.unplanned);
  const apps = useApps().data ?? [];
  const refused = apps.filter((a) => a.wardKeyRefused && (!app || a.appId === app));
  const only = app || (apps.length === 1 ? apps[0].appId : "");
  const see = (state: "FAILED" | "ACCEPTED") => only && <Link to="/apps/$app/notifications" params={{ app: only }} search={{ state }} className={moreLink}>{t("flow.see")}</Link>;
  return (
    <Todos title={t("overview.todo")} count={refused.length + emailless.length + Number(accepted > 0) + Number(unplanned > 0)} done={t("overview.todoNone")} loading={q.isPending} error={null}>
      {unplanned > 0 && <Todo tone="bad" title={t("overview.unplannedTitle", { count: unplanned })} action={see("FAILED")}>{t("overview.unplanned")}</Todo>}
      {refused.map((a) => (
        <Todo key={a.appId} tone="bad" title={t("overview.wardKeyTitle", { name: a.name })} action={<Link to="/apps/$app/settings" params={{ app: a.appId }} className={moreLink}>{t("channels.appSettings")}</Link>}>
          {t(a.operators ? "overview.wardKeyOperators" : "overview.wardKey")}
        </Todo>
      ))}
      {emailless.map((a) => (
        <Todo key={a.appId} icon={<Mail />} title={t("channels.email.title")} action={<Link to="/apps/$app/channels" params={{ app: a.appId }} className={moreLink}>{t("flow.setUp")}</Link>}>
          {t("overview.emailless", { name: a.name })}
        </Todo>
      ))}
      {accepted > 0 && <Todo icon={<Clock />} title={t("overview.acceptedTitle", { count: accepted })} action={see("ACCEPTED")}>{t("overview.accepted")}</Todo>}
    </Todos>
  );
}

// Flow is where the newest notifications of the range went, or what it will
// look like with the next step there.
function Flow({ app, hours }: { app: string; hours: number }) {
  const { t } = useTranslation();
  const apps = useApps().data ?? [];
  const q = useQuery(recentQuery(app, hours));
  const all = useMemo(() => ways(q.data?.views ?? []), [q.data]);
  const n = q.data?.views.length ?? 0;
  const first = app || apps[0]?.appId;
  return (
    <Section flush title={t("flow.title")} description={!q.data || n === 0 ? t("flow.hint") : t(q.data.more ? "flow.newest" : "flow.whole", { count: n, value: count(n) })}>
      <ErrorAlert error={q.error} className="m-4 w-auto sm:m-5" />
      {q.isPending ? (
        <Skeleton className="m-4 h-80 sm:m-5" />
      ) : (
        q.data &&
        (all.length === 0 ? (
          <FlowEmpty
            columns={(["event", "template", "channel", "result"] as const).map((c) => ({ title: t(`flow.columns.${c}`), kind: c }))}
            action={
              first && (
                <>
                  <Button size="sm" nativeButton={false} render={<Link to="/apps/$app/channels" params={{ app: first }} />}>
                    {t("flow.empty.channels")}
                    <ArrowRight />
                  </Button>
                  <Button size="sm" variant="outline" nativeButton={false} render={<Link to="/apps/$app/templates" params={{ app: first }} />}>{t("flow.empty.templates")}</Button>
                </>
              )
            }
          >
            {t("flow.empty.text")}
          </FlowEmpty>
        ) : (
          <FlowView ways={all} apps={apps} from={toDay(new Date(Date.now() - hours * 3_600_000))} />
        ))
      )}
    </Section>
  );
}

// Failures ranks why deliveries failed, each leading to those it counts.
function Failures({ app, hours }: { app: string; hours: number }) {
  const { t } = useTranslation();
  const navigate = page.useNavigate();
  const reason = useReason();
  const channelName = useChannelName();
  const apps = useApps().data ?? [];
  const q = useQuery(overviewQuery(app, hours));
  if (q.error) return null;
  const { failed } = sums(q.data);
  return (
    <Section title={t("overview.failures")} description={t("overview.failuresHint")}>
      {q.isPending ? (
        <Skeleton className="h-32" />
      ) : (
        <BarList
          label={t("overview.failures")}
          format={count}
          total={failed}
          empty={t("overview.nothingWrong")}
          items={(q.data.failures ?? []).map((f) => {
            const name = f.reason ? reason(f.reason) : t("overview.noReason");
            return {
              key: `${f.appId} ${f.channel} ${f.reason}`,
              name,
              label: name,
              icon: <ChannelTile channel={f.channel} />,
              value: int(f.count),
              color: channelColor(f.channel),
              note: app || apps.length < 2 ? channelName(f.channel) : t("overview.channelOf", { channel: channelName(f.channel), name: apps.find((a) => a.appId === f.appId)?.name ?? f.appId }),
              onOpen: () => void navigate({ to: "/apps/$app/notifications", params: { app: f.appId }, search: { channel: f.channel, delivery: "FAILED", from: toDay(new Date(q.data.since)) } }),
            };
          })}
        />
      )}
    </Section>
  );
}

// Channels is the range by channel, in numbers.
function Channels({ app, hours }: { app: string; hours: number }) {
  const { t } = useTranslation();
  const q = useQuery(overviewQuery(app, hours));
  const col = columns<ChannelCount>();
  const cols = col.columns([
    col.accessor("channel", { header: t("fields.channel"), cell: ({ getValue }) => <span className="flex items-center gap-2.5"><ChannelTile channel={getValue()} /><ChannelName channel={getValue()} bare className="font-medium" /></span> }),
    col.display({ id: "bar", header: () => <span className="sr-only">{t("overview.share")}</span>, meta: { className: "max-sm:hidden sm:w-1/3" }, cell: ({ row }) => <Shares counts={row.original} /> }),
    ...ends.map((k) =>
      col.accessor((c) => int(c[k]), { id: k, header: t(`counts.${k}`), meta: { align: "right" }, cell: ({ getValue }) => <span className={cn(!getValue() && "text-muted-foreground", k === "failed" && getValue() > 0 && "font-medium text-destructive")}>{count(getValue())}</span> }),
    ),
  ]);
  return (
    <Section flush title={t("overview.byChannel")} description={t("overview.byChannelHint")}>
      <DataTable columns={cols} rowId={(c) => c.channel} data={q.data?.channels ?? []} loading={q.isPending} empty={t("overview.none")} />
    </Section>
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

function Apps() {
  const { t } = useTranslation();
  const apps = useApps();
  return (
    <Section flush title={t("nav.apps")}>
      <div>
        <div className="flex items-center gap-4 border-b px-4 py-4 sm:px-5">
          <Picture />
          <p className="text-xs text-pretty text-muted-foreground">{t("overview.appsHint")}</p>
        </div>
        <List loading={apps.isPending}>
          {apps.data?.map((a) => (
            <ListItem key={a.appId} className="justify-start">
              <AppMark {...markOf(a)} size="sm" beside />
              <Link to="/apps/$app/notifications" params={{ app: a.appId }} className="text-link truncate font-medium">{a.name}</Link>
            </ListItem>
          ))}
        </List>
      </div>
    </Section>
  );
}
