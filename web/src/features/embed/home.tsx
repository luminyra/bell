import { HomeBody, Unserved, useHost } from "@luminyra/console/embed";
import { useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";

import { useWaiting, Waiting } from "@/features/overview/waiting";
import { useApps } from "@/hooks/use-apps";
import { count, int } from "@/lib/format";
import { overviewQuery } from "@/lib/queries";
import { sums } from "@/lib/spans";

const hours = 24;

// Home is bell on the first page of a unified console: how the notifications of
// the last day went, and what needs doing.
export function Home() {
  const { t } = useTranslation();
  const app = useHost()?.app ?? "";
  const apps = useApps().data;
  const { data: o, error } = useQuery(overviewQuery(app, hours));
  const found = useWaiting(app, hours);
  if (app && apps && !apps.some((a) => a.appId === app)) return <Unserved />;
  const { sent, failed, pending } = sums(o);
  return (
    <HomeBody
      loading={!o}
      error={o ? null : error}
      figures={[
        { label: t("embedded.sent"), value: count(sent) },
        { label: t("counts.failed"), value: count(failed), tone: failed ? "bad" : undefined },
        { label: t("counts.pending"), value: count(pending + int(o?.accepted)) },
      ]}
      count={found.count}
      done={t("overview.todoNone")}
    >
      <Waiting {...found} />
    </HomeBody>
  );
}
