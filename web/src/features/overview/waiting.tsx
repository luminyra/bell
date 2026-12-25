import { moreLink, Todo } from "@luminyra/console/overview";
import { useQueries, useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Clock, Mail } from "lucide-react";
import { useTranslation } from "react-i18next";

import { useApps } from "@/hooks/use-apps";
import { int } from "@/lib/format";
import { channelsQuery, overviewQuery } from "@/lib/queries";

// useWaiting finds what needs doing in one app, or in every one: apps whose key
// ward refuses or whose email is not set up, and notifications of the range that bell could not or
// did not yet plan.
export function useWaiting(app: string, hours: number) {
  const { data: o } = useQuery(overviewQuery(app, hours));
  const apps = (useApps().data ?? []).filter((a) => !app || a.appId === app);
  // How an app is set up changes little.
  const setups = useQueries({ queries: apps.map((a) => ({ ...channelsQuery(a.appId), staleTime: 5 * 60_000 })) });
  const emailless = apps.filter((_, i) => setups[i].data?.some((c) => c.channel === "CHANNEL_EMAIL" && c.setup !== "CHANNEL_SETUP_ON"));
  const refused = apps.filter((a) => a.wardKeyRefused);
  const [accepted, unplanned] = [int(o?.accepted), int(o?.unplanned)];
  return { accepted, unplanned, refused, emailless, only: apps.length === 1 ? apps[0].appId : "", count: refused.length + emailless.length + Number(accepted > 0) + Number(unplanned > 0) };
}

// Waiting is each of those, and where it is dealt with. The notifications have
// a list where they are of one app.
export function Waiting({ accepted, unplanned, refused, emailless, only }: ReturnType<typeof useWaiting>) {
  const { t } = useTranslation();
  const see = (state: "FAILED" | "ACCEPTED") => only && <Link to="/apps/$app/notifications" params={{ app: only }} search={{ state }} className={moreLink}>{t("flow.see")}</Link>;
  return (
    <>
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
    </>
  );
}
