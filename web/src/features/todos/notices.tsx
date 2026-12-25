import { ErrorAlert } from "@luminyra/console/error-alert";
import { useAction } from "@luminyra/console/lib/use-action";
import { Row, Settings } from "@luminyra/console/section";
import { Switch } from "@luminyra/console/ui/switch";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";

import { api, type MyNotices } from "@/lib/api";
import { noticesQuery } from "@/lib/queries";
import { qk } from "@/lib/query-keys";

const ways = [["email", "CHANNEL_EMAIL"], ["push", "CHANNEL_PUSH"]] as const;

// Notices is by which ways besides the list the operator hears of reports. The
// list has them whatever they choose.
export function Notices() {
  const { t } = useTranslation();
  const queries = useQueryClient();
  const q = useQuery(noticesQuery);
  const save = useAction({ mutationFn: (next: MyNotices) => api.put<MyNotices>("inbox/notices", next), onSuccess: (saved: MyNotices) => queries.setQueryData(qk.notices(), saved) });
  if (!q.data) return <ErrorAlert error={q.error} />;
  const { email = false, push = false, channels = [] } = q.data;
  const now = { email, push };
  return (
    <Settings className="mt-2">
      <Row title={t("todos.notices.title")} description={t("todos.notices.hint")}>
        <div className="flex flex-col gap-3 text-sm">
          {ways.map(([way, channel]) => (
            <label key={way} className="flex items-center gap-3">
              <Switch size="sm" checked={now[way]} disabled={save.isPending} onCheckedChange={(on) => save.mutate({ ...now, [way]: on })} />
              <span>
                {t(`todos.notices.${way}`)}
                {!channels.includes(channel) && <span className="ml-2 text-muted-foreground">{t("todos.notices.off")}</span>}
              </span>
            </label>
          ))}
          <ErrorAlert error={save.error} />
        </div>
      </Row>
    </Settings>
  );
}
