import { DataTable } from "@luminyra/console/data-table/data-table";
import { EmptyState } from "@luminyra/console/empty-state";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { Copyable, Facts } from "@luminyra/console/facts";
import { columns } from "@luminyra/console/lib/table";
import { PageHeader } from "@luminyra/console/page-header";
import { Section } from "@luminyra/console/section";
import { Button } from "@luminyra/console/ui/button";
import { Card } from "@luminyra/console/ui/card";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@luminyra/console/ui/input-group";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi } from "@tanstack/react-router";
import { Search, UserRound } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { ChannelName } from "@/components/labels";
import type { Preferences as Shape } from "@/lib/api";
import { languageName } from "@/lib/format";
import { preferencesQuery, useApp } from "@/lib/queries";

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
      <FindUser key={`${app} ${user}`} value={user} onFind={(user) => void navigate({ to: "/apps/$app/preferences", params: { app }, search: user ? { user } : {} })} />
      <ErrorAlert error={q.error} className="mb-4" />
      {!user ? (
        <Card className="py-0">
          <EmptyState icon={UserRound}>{t("preferences.start")}</EmptyState>
        </Card>
      ) : q.isPending ? (
        <Skeleton className="h-64 rounded-2xl" />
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
    <form role="search" className="mb-6 flex max-w-xl items-center gap-2" onSubmit={(e) => { e.preventDefault(); onFind(text.trim()); }}>
      <InputGroup className="h-10 min-w-0 flex-1">
        <InputGroupAddon>
          <Search />
        </InputGroupAddon>
        <InputGroupInput type="search" autoComplete="off" spellCheck={false} aria-label={t("preferences.find")} placeholder={t("preferences.find")} value={text} onChange={(e) => setText(e.target.value)} />
      </InputGroup>
      <Button type="submit" size="lg" variant="outline" className="h-10">{t("common.search")}</Button>
    </form>
  );
}

function Shown({ app: id, user, preferences: p }: { app: string; user: string; preferences: Shape }) {
  const { t } = useTranslation();
  const app = useApp(id);
  const quiet = p.quietHours?.start && p.quietHours.end;
  const required = new Set(app?.categories?.filter((c) => c.required).map((c) => c.name));
  type OptOut = NonNullable<Shape["optOuts"]>[number];
  const col = columns<OptOut>();
  const cols = col.columns([
    col.accessor("category", { header: t("fields.category"), cell: ({ getValue }) => <span className="flex flex-wrap items-center gap-2 font-medium">{getValue()}{required.has(getValue()) && <span className="text-xs font-normal text-muted-foreground">{t("preferences.required")}</span>}</span> }),
    col.accessor((o) => o.channel ?? "", {
      id: "channel",
      header: t("fields.channel"),
      cell: ({ row: { original: o } }) => (o.channel && o.channel !== "CHANNEL_UNSPECIFIED" ? <ChannelName channel={o.channel} /> : t("preferences.everyChannel")),
    }),
  ]);
  return (
    <div className="grid gap-6 lg:grid-cols-12">
      <Section className="self-start lg:col-span-5" title={t("preferences.delivery")}>
        <Facts
          align="end"
          items={[
            [t("recipient.userId"), <Copyable key="user" value={user} />],
            [t("preferences.language"), p.locale ? languageName(p.locale) : app ? t("preferences.appDefault", { name: languageName(app.defaultLocale) }) : ""],
            [t("preferences.quiet"), quiet ? `${p.quietHours?.start} – ${p.quietHours?.end}` : t("preferences.none")],
            [t("preferences.timeZone"), p.timeZone || "UTC"],
          ]}
        />
      </Section>
      <Section flush className="self-start lg:col-span-7" title={t("preferences.optOuts")} description={t("preferences.optOutsHint")}>
        <DataTable columns={cols} rowId={(o) => `${o.category} ${o.channel}`} data={p.optOuts ?? []} empty={t("preferences.noOptOuts")} />
      </Section>
    </div>
  );
}
