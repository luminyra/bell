import { AppMark } from "@luminyra/console/app-mark";
import { EntityIcon } from "@luminyra/console/entity-icon";
import { Facts } from "@luminyra/console/facts";
import { FlowGraph, FlowKey, type FlowLink, type FlowNode } from "@luminyra/console/flow-graph";
import { Button } from "@luminyra/console/ui/button";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@luminyra/console/ui/table";
import { Link } from "@tanstack/react-router";
import { cn } from "cn";
import { ArrowRight, CircleAlert, CircleCheck, CircleHelp, CircleSlash, Clock, Ellipsis, TriangleAlert } from "lucide-react";
import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";

import { channelColor, ChannelTile, TemplateTile, useChannelName, useEvent, useReason } from "@/components/labels";
import { markOf } from "@/hooks/use-apps";
import type { App, Channel, DeliveryState } from "@/lib/api";
import { type Band, flowColumns, graph, isFailing, type Place, rest, type Way } from "@/lib/flow";
import { count } from "@/lib/format";

const percent = (part: number, whole: number) => {
  const p = whole ? (part / whole) * 100 : 0;
  return `${p > 0 && p < 10 ? p.toFixed(1) : Math.round(p)}%`;
};

// The delivery state that the notifications page filters a result by.
const stateOf = (result: string): DeliveryState | undefined => (result === "pending" ? "PENDING" : result === "notSent:rate_limited" ? "THROTTLED" : result === "notSent:expired" ? "EXPIRED" : result.startsWith("notSent:") ? "SKIPPED" : result.startsWith("failed:") && result !== "failed:unplanned" ? "FAILED" : undefined);

// FlowView draws where the notifications of a range went: from what happened
// through its template and channel to how each delivery ended. Bands wear the
// channel's color; those where a tenth failed wear the alert's.
export function FlowView({ ways, apps, from }: { ways: Way[]; apps: App[]; from: string }) {
  const { t } = useTranslation();
  const channelName = useChannelName();
  const reason = useReason();
  const event = useEvent();
  const { places, bands, total } = useMemo(() => graph(ways), [ways]);

  // What a place is called, and a second line where that says more.
  const words = (p: Place): { label: string; sub?: string } => {
    switch (flowColumns[p.column]) {
      case "event":
        return p.key.startsWith("app:") ? { label: t("flow.fromApp"), sub: apps.find((a) => `app:${a.appId}` === p.key)?.name ?? p.key.slice(4) } : { label: event(p.key), sub: p.key.split(".")[0] };
      case "template":
        return { label: p.key === rest ? t("flow.rest") : p.key };
      case "channel":
        return { label: p.key ? channelName(p.key as Channel) : t("flow.noChannel") };
      default: {
        const [kind, why] = p.key.split(":");
        if (kind === "sent" || kind === "pending") return { label: t(`counts.${kind}`) };
        return { label: why === "unplanned" ? t("notification.NOTIFICATION_STATE_FAILED") : why ? reason(why) : t("overview.noReason"), sub: t(kind === "failed" ? "counts.failed" : "counts.notSent") };
      }
    }
  };
  const said = new Map(places.map((p) => [p.id, words(p)]));
  const at = new Map(places.map((p) => [p.id, p]));

  const nodes = places.map((p): FlowNode => {
    const { label, sub } = said.get(p.id)!;
    const result = p.column === 3;
    const tone = result ? (p.failed ? "bad" : p.notSent ? "off" : p.key === "pending" ? "warn" : "ok") : isFailing(p) ? "bad" : "ok";
    return {
      id: p.id,
      column: p.column,
      label,
      sub: sub ?? t("flow.deliveries", { count: p.count, value: count(p.count) }),
      icon: <PlaceIcon place={p} apps={apps} />,
      tone,
      state: tone === "ok" ? undefined : result ? t(p.failed ? "counts.failed" : p.notSent ? "counts.notSent" : "counts.pending") : t("flow.failedShare", { share: percent(p.failed, p.count) }),
      value: result ? count(p.count) : percent(p.count, total),
    };
  });
  const links = bands.map((b): FlowLink => ({
    from: b.from,
    to: b.to,
    value: b.count,
    tone: isFailing(b) ? "bad" : "ok",
    color: b.channel === null ? "var(--chart-other)" : channelColor(b.channel),
    tip: (
      <>
        <span className="font-medium tabular-nums">{t("flow.deliveries", { count: b.count, value: count(b.count) })}</span>
        {b.failed > 0 && <span className="text-destructive tabular-nums">{t("flow.failedShare", { share: percent(b.failed, b.count) })}</span>}
      </>
    ),
  }));
  return (
    <FlowGraph
      label={t("flow.summary", { count: total, value: count(total) })}
      columns={flowColumns.map((c) => ({ title: t(`flow.columns.${c}`), share: c === "template" ? 1.25 : 1 }))}
      nodes={nodes}
      links={links}
      search={t("flow.search")}
      filters={[{ id: "broken", label: t("flow.problems"), icon: <TriangleAlert />, test: (n) => n.tone === "bad" }]}
      table={(kept) => <FlowTable bands={bands.filter((b) => kept.has(b.from) && kept.has(b.to))} at={at} apps={apps} label={(p) => said.get(p.id)!.label} />}
      detail={(n) => <Detail place={at.get(n.id)!} total={total} apps={apps} from={from} />}
      legend={
        <>
          <FlowKey color="var(--chart-1)" width={5}>{t("flow.width")}</FlowKey>
          <FlowKey color="var(--destructive)" dashed>{t("flow.broken")}</FlowKey>
        </>
      }
    />
  );
}

function PlaceIcon({ place: p, apps }: { place: Place; apps: App[] }) {
  switch (flowColumns[p.column]) {
    case "event": {
      const app = apps.find((a) => `app:${a.appId}` === p.key);
      return app ? <AppMark {...markOf(app)} size="sm" beside className="rounded-md" /> : p.key.startsWith("app:") ? <EntityIcon kind="application" /> : <TemplateTile name={p.key} />;
    }
    case "template":
      return <EntityIcon kind="template" mark={p.key === rest ? <Ellipsis /> : undefined} />;
    case "channel":
      return p.key ? <ChannelTile channel={p.key as Channel} /> : <EntityIcon kind="channel" mark={<CircleHelp />} />;
    default:
      return <EntityIcon kind="result" mark={p.failed ? <CircleAlert className="text-destructive" /> : p.notSent ? <CircleSlash /> : p.key === "pending" ? <Clock className="text-warning" /> : <CircleCheck className="text-success" />} />;
  }
}

// Detail is a place's figures and the way to the notifications they count.
function Detail({ place: p, total, apps, from }: { place: Place; total: number; apps: App[]; from: string }) {
  const { t } = useTranslation();
  const column = flowColumns[p.column];
  const search = column === "event" ? (p.key.startsWith("app:") ? {} : { template: p.key }) : column === "template" ? { template: p.key } : column === "channel" ? { channel: (p.key || undefined) as Channel | undefined } : { delivery: stateOf(p.key) };
  const own = [...p.apps].sort((a, b) => b[1] - a[1]);
  const hint = column === "result" && t(`flow.next.${p.key === "failed:unplanned" ? "unplanned" : p.failed ? "failed" : p.notSent ? (p.key === "notSent:not_configured" ? "notConfigured" : "notSent") : p.key === "pending" ? "pending" : "sent"}`);
  return (
    <>
      <Facts
        align="end"
        items={[
          [t("notifications.deliveries"), <span key="n" className="tabular-nums">{count(p.count)}</span>],
          [t("flow.ofAll"), <span key="of" className="tabular-nums">{percent(p.count, total)}</span>],
          column !== "result" && [t("counts.failed"), <span key="failed" className={cn("tabular-nums", isFailing(p) && "font-medium text-destructive")}>{`${count(p.failed)}, ${percent(p.failed, p.count)}`}</span>],
        ]}
      />
      {hint && <p className="text-xs text-pretty text-muted-foreground">{hint}</p>}
      {p.key !== rest &&
        own.map(([app, n]) => (
          <Button key={app} size="sm" variant="outline" className="justify-between" nativeButton={false} render={p.key === "notSent:not_configured" ? <Link to="/apps/$app/channels" params={{ app }} /> : <Link to="/apps/$app/notifications" params={{ app }} search={{ ...search, from, ...(p.key === "failed:unplanned" ? { state: "FAILED" as const } : {}) }} />}>
            <span className="truncate">{p.key === "notSent:not_configured" ? t("flow.setUp") : own.length > 1 ? t("flow.seeOf", { name: apps.find((a) => a.appId === app)?.name ?? app, value: count(n) }) : t("flow.see")}</span>
            <ArrowRight />
          </Button>
        ))}
    </>
  );
}

// few is how many bands a part of the table shows at first.
const few = 6;

// FlowTable is the flow as rows, for narrow screens and for who prefers them.
function FlowTable({ bands, at, apps, label }: { bands: Band[]; at: Map<string, Place>; apps: App[]; label: (p: Place) => string }) {
  const { t } = useTranslation();
  return (
    <div className="flex flex-col gap-4 py-4">
      {[1, 2, 3].map((column) => (
        <Bands key={column} title={t("flow.fromTo", { from: t(`flow.columns.${flowColumns[column - 1]}`), to: t(`flow.columns.${flowColumns[column]}`) })} bands={bands.filter((b) => at.get(b.to)!.column === column)} at={at} apps={apps} label={label} />
      ))}
    </div>
  );
}

function Bands({ title, bands, at, apps, label }: { title: string; bands: Band[]; at: Map<string, Place>; apps: App[]; label: (p: Place) => string }) {
  const { t } = useTranslation();
  const [all, setAll] = useState(false);
  // Those that fail come first: they are what the table is searched for.
  const sorted = [...bands].sort((a, b) => Number(isFailing(b)) - Number(isFailing(a)) || b.count - a.count);
  return (
    <section aria-label={title}>
      <h3 className="mb-1 px-4 text-xs font-medium text-muted-foreground sm:px-5">{title}</h3>
      <Table>
        <TableHeader>
          <TableRow className="hover:bg-transparent">
            <TableHead className="pl-4 sm:pl-5">{t("flow.way")}</TableHead>
            <TableHead className="text-right">{t("notifications.deliveries")}</TableHead>
            <TableHead className="pr-4 text-right sm:pr-5">{t("counts.failed")}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {(all ? sorted : sorted.slice(0, few)).map((b) => {
            const [from, to] = [at.get(b.from)!, at.get(b.to)!];
            return (
              <TableRow key={`${b.from} ${b.to}`}>
                <TableCell className="w-full max-w-0 pl-4 sm:pl-5">
                  <span className="flex min-w-0 items-center gap-2 max-sm:flex-col max-sm:items-start max-sm:gap-1">
                    <span className="flex max-w-full min-w-0 items-center gap-2">
                      <PlaceIcon place={from} apps={apps} />
                      <span className="truncate">{label(from)}</span>
                    </span>
                    <ArrowRight className="size-4 shrink-0 text-muted-foreground max-sm:hidden" aria-hidden="true" />
                    <span className="sr-only">{t("flow.to")} </span>
                    <span className="flex max-w-full min-w-0 items-center gap-2 text-muted-foreground max-sm:pl-4">
                      <PlaceIcon place={to} apps={apps} />
                      <span className="truncate">{label(to)}</span>
                    </span>
                  </span>
                </TableCell>
                <TableCell className="text-right tabular-nums">{count(b.count)}</TableCell>
                <TableCell className={cn("pr-4 text-right tabular-nums sm:pr-5", isFailing(b) ? "font-medium text-destructive" : "text-muted-foreground")}>{percent(b.failed, b.count)}</TableCell>
              </TableRow>
            );
          })}
        </TableBody>
      </Table>
      {!all && bands.length > few && (
        <Button size="sm" variant="ghost" className="mt-1 ml-1.5 text-link sm:ml-2.5" onClick={() => setAll(true)}>
          {t("flow.showAll", { count: bands.length })}
        </Button>
      )}
    </section>
  );
}
