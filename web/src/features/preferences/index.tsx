import { StatusPill } from "@luminyra/console/cells";
import { EmptyState } from "@luminyra/console/empty-state";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { Copyable, Facts } from "@luminyra/console/facts";
import { PageHeader } from "@luminyra/console/page-header";
import { Section } from "@luminyra/console/section";
import { Button } from "@luminyra/console/ui/button";
import { Card } from "@luminyra/console/ui/card";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@luminyra/console/ui/input-group";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@luminyra/console/ui/table";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi } from "@tanstack/react-router";
import { cn } from "cn";
import { BellOff, Check, Lock, Moon, Search, Sun, UserRound } from "lucide-react";
import { type CSSProperties, useState } from "react";
import { useTranslation } from "react-i18next";

import { ChannelTile, useChannelName } from "@/components/labels";
import { useApp } from "@/hooks/use-apps";
import { type App, type Channel, channels, type Preferences as Shape } from "@/lib/api";
import { languageName } from "@/lib/format";
import { channelsQuery, preferencesQuery } from "@/lib/queries";
import { isQuiet, minute, nowIn, spansOf } from "@/lib/quiet";

const page = getRouteApi("/apps/$app/preferences");

// Preferences shows what a user chose about their notifications. Only they
// and the app's backend change it.
export function Preferences() {
  const { t } = useTranslation();
  const { app } = page.useParams();
  const { user = "" } = page.useSearch();
  const navigate = page.useNavigate();
  const q = useQuery(preferencesQuery(app, user));
  return (
    <>
      <PageHeader title={t("nav.pages.preferences")} description={t("preferences.description")} />
      <Card className="mb-5 gap-0 py-0">
        <FindUser key={`${app} ${user}`} value={user} onFind={(user) => void navigate({ to: "/apps/$app/preferences", params: { app }, search: user ? { user } : {} })} />
        {!user && <EmptyState icon={UserRound}>{t("preferences.start")}</EmptyState>}
      </Card>
      <ErrorAlert error={q.error} className="mb-4" />
      {!user ? null : q.isPending ? (
        <Skeleton className="h-64 rounded-xl" />
      ) : (
        q.data && <Shown app={app} user={user} preferences={q.data} />
      )}
    </>
  );
}

function FindUser({ value, onFind }: { value: string; onFind: (user: string) => void }) {
  const { t } = useTranslation();
  const [text, setText] = useState(value);
  return (
    <form role="search" className={cn("flex items-center gap-2 px-4 py-2.5 sm:px-5", !value && "border-b")} onSubmit={(e) => { e.preventDefault(); onFind(text.trim()); }}>
      <InputGroup className="h-8 min-w-0 flex-1 sm:max-w-80">
        <InputGroupAddon>
          <Search />
        </InputGroupAddon>
        <InputGroupInput type="search" autoComplete="off" spellCheck={false} aria-label={t("preferences.find")} placeholder={t("preferences.find")} value={text} onChange={(e) => setText(e.target.value)} />
      </InputGroup>
      <Button type="submit" size="sm" variant="outline">{t("common.search")}</Button>
    </form>
  );
}

function Shown({ app: id, user, preferences: p }: { app: string; user: string; preferences: Shape }) {
  const { t } = useTranslation();
  const app = useApp(id);
  return (
    <div className="grid gap-5 lg:grid-cols-12">
      <Section className="self-start lg:col-span-5" title={t("preferences.delivery")}>
        <Facts
          align="end"
          items={[
            [t("recipient.userId"), <Copyable key="user" value={user} />],
            [t("preferences.language"), p.locale ? languageName(p.locale) : app ? t("preferences.appDefault", { name: languageName(app.defaultLocale) }) : ""],
            [t("preferences.timeZone"), p.timeZone || "UTC"],
          ]}
        />
      </Section>
      <Quiet preferences={p} />
      {app && <Choices app={app} preferences={p} />}
    </div>
  );
}

// Quiet draws the user's quiet hours over a day of theirs, and says whether
// they run now and what waits for their end.
function Quiet({ preferences: { quietHours: q, timeZone = "" } }: { preferences: Shape }) {
  const { t } = useTranslation();
  const now = nowIn(timeZone);
  const at = `${(minute(now) / 1440) * 100}%`;
  if (!q?.start || !q.end) {
    return (
      <Section className="self-start lg:col-span-7" title={t("preferences.quiet")}>
        <p className="flex items-center gap-2.5 text-sm text-muted-foreground"><Sun className="size-4.5 shrink-0" aria-hidden="true" />{t("preferences.noQuiet")}</p>
      </Section>
    );
  }
  const quiet = isQuiet(q.start, q.end, now);
  return (
    <Section className="self-start lg:col-span-7" title={t("preferences.quiet")} description={t("preferences.quietHint")} action={<StatusPill tone={quiet ? "info" : "off"}>{t(quiet ? "preferences.quietNow" : "preferences.quietNotNow")}</StatusPill>}>
      <p className="flex items-center gap-2 text-sm font-medium tabular-nums">
        <Moon className="size-4 text-brand-ink" aria-hidden="true" />
        {q.start} – {q.end}
        <span className="font-normal text-muted-foreground">{t("preferences.quietZone", { zone: timeZone || "UTC", now })}</span>
      </p>
      <div aria-hidden="true">
        <div className="relative h-7 rounded-md bg-muted">
          {spansOf(q.start, q.end).map(([a, b]) => (
            <span key={a} className="absolute inset-y-0 left-(--from) w-(--part) rounded-md bg-primary/75" style={{ "--from": `${(a / 1440) * 100}%`, "--part": `${((b - a) / 1440) * 100}%` } as CSSProperties} />
          ))}
          <span className="absolute -inset-y-1 left-(--now) w-0.5 -translate-x-1/2 rounded-full bg-foreground ring-2 ring-card" style={{ "--now": at } as CSSProperties} />
        </div>
        <div className="mt-2 flex justify-between text-xs text-muted-foreground tabular-nums">
          {["00:00", "06:00", "12:00", "18:00", "24:00"].map((h) => <span key={h}>{h}</span>)}
        </div>
      </div>
      <p className="text-sm text-pretty text-muted-foreground">{t("preferences.quietWhat")}</p>
    </Section>
  );
}

// Choices is what the user takes: every category of the app by the channels
// that are set up or were opted out of, so that what is off shows among what
// is on.
function Choices({ app, preferences: p }: { app: App; preferences: Shape }) {
  const { t } = useTranslation();
  const channelName = useChannelName();
  const setups = useQuery({ ...channelsQuery(app.appId), staleTime: 60_000 });
  const out = p.optOuts ?? [];
  const isOut = (category: string, channel: Channel) => out.some((o) => o.category === category && (!o.channel || o.channel === "CHANNEL_UNSPECIFIED" || o.channel === channel));
  const on = setups.data?.filter((c) => c.setup === "CHANNEL_SETUP_ON").map((c) => c.channel) ?? [];
  const shown = channels.filter((c) => on.includes(c) || out.some((o) => o.channel === c));
  // A category that the configuration has no more may still be opted out of.
  const names = [...new Set([...(app.categories ?? []).map((c) => c.name), ...out.map((o) => o.category)])];
  const required = new Set(app.categories?.filter((c) => c.required).map((c) => c.name));
  return (
    <Section flush className="lg:col-span-12" title={t("preferences.choices")} description={t(out.length ? "preferences.choicesHint" : "preferences.noOptOuts")}>
      <ErrorAlert error={setups.error} className="m-4 w-auto sm:m-5" />
      {setups.isPending ? (
        <Skeleton className="m-5 h-40" />
      ) : (
        <Table>
          <TableHeader>
            <TableRow className="hover:bg-transparent">
              <TableHead className="pl-4 sm:pl-5">{t("fields.category")}</TableHead>
              {shown.map((c) => (
                <TableHead key={c} className="px-1 text-center sm:px-3">
                  <span className="inline-flex flex-col items-center gap-1 py-2">
                    <ChannelTile channel={c} />
                    {channelName(c)}
                  </span>
                </TableHead>
              ))}
            </TableRow>
          </TableHeader>
          <TableBody>
            {names.map((name) => (
              <TableRow key={name}>
                <TableCell className="pl-4 sm:pl-5">
                  <span className="font-medium max-sm:text-xs [overflow-wrap:anywhere] whitespace-normal">{name}</span>
                  {required.has(name) && <span className="block text-xs whitespace-normal text-muted-foreground">{t("preferences.required")}</span>}
                </TableCell>
                {shown.map((c) => (
                  <TableCell key={c} className="px-1 text-center sm:px-3">
                    <Choice out={isOut(name, c)} required={required.has(name)} />
                  </TableCell>
                ))}
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
    </Section>
  );
}

function Choice({ out, required }: { out: boolean; required: boolean }) {
  const { t } = useTranslation();
  const [Icon, look, words] = required ? ([Lock, "text-success", out ? "preferences.outButSent" : "preferences.always"] as const) : out ? ([BellOff, "text-muted-foreground", "preferences.out"] as const) : ([Check, "text-success", "preferences.in"] as const);
  return (
    <span className="inline-flex items-center gap-1.5 text-xs whitespace-normal text-muted-foreground max-sm:flex-col max-sm:gap-1">
      <Icon className={cn("size-4", look)} aria-hidden="true" />
      {t(words)}
    </span>
  );
}
