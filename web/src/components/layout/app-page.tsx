import { ErrorAlert } from "@luminyra/console/error-alert";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { useQuery } from "@tanstack/react-query";
import { Link, Outlet, useParams } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";

import { Missing } from "@/components/missing";
import { useApps } from "@/hooks/use-apps";
import { appsQuery } from "@/lib/queries";

// AppPage is the page of the address, unless that is of an app that bell does
// not serve: it says so once, for every page of an app.
export function AppPage() {
  const { app } = useParams({ strict: false });
  const apps = useApps().data;
  if (app === undefined || !apps || apps.some((a) => a.appId === app)) return <Outlet />;
  return <NoApp key={app} id={app} />;
}

// NoApp reads the list anew before it says that the app is not on it: somebody
// may have added it since.
function NoApp({ id }: { id: string }) {
  const { t } = useTranslation();
  const q = useQuery({ ...appsQuery, refetchOnMount: "always" });
  if (!q.isFetchedAfterMount) {
    return (
      <div role="status" aria-label={t("common.loading")}>
        <h1 className="sr-only">{t("common.loading")}</h1>
        <Skeleton className="h-96 rounded-xl" />
      </div>
    );
  }
  if (q.error) return <ErrorAlert error={q.error} />;
  return <Missing title={t("missing.app")} link={<Link to="/" />} to={t("missing.toOverview")}>{t("missing.appHint", { id })}</Missing>;
}
