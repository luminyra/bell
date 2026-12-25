import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { List, ListItem, Section } from "@luminyra/console/section";
import { Badge } from "@luminyra/console/ui/badge";
import { Button } from "@luminyra/console/ui/button";
import { When } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { History } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";

import { DiffView } from "@/components/diff-view";
import { useSession } from "@/context/session";
import { api, type App, type Channel, channelPath, type ChannelVersion } from "@/lib/api";
import { channelVersionsQuery } from "@/lib/queries";

import { useSettingName } from "./settings-form";

// Versions lists the saves of a channel's settings, and makes an earlier one
// live again once what that changes was seen.
export function Versions({ app, channel }: { app: App; channel: Channel }) {
  const { t } = useTranslation();
  const { me } = useSession();
  const q = useQuery(channelVersionsQuery(app.appId, channel));
  const [target, setTarget] = useState<ChannelVersion>();
  const nameOf = useSettingName(channel);
  const live = q.data?.find((v) => v.live);
  const lines = (v?: ChannelVersion) => Object.entries({ ...v?.settings, ...v?.secretHints }).map(([k, x]) => `${nameOf(k)}: ${x}`).sort();
  return (
    <Section flush title={t("channelVersions.title")} description={t("channelVersions.hint")}>
      <ErrorAlert error={q.error} className="m-4 w-auto" />
      {!q.error && (
        <List loading={q.isPending} empty={q.data?.length === 0 && t("channelVersions.none")}>
          {q.data?.map((v) => (
            <ListItem key={v.version}>
              <span className="flex min-w-0 flex-col">
                <span className="flex items-center gap-2 font-medium tabular-nums">
                  v{v.version}
                  {v.live && <Badge variant="success">{t("versions.live")}</Badge>}
                </span>
                <span className="flex min-w-0 flex-wrap gap-x-2 text-xs text-muted-foreground">
                  <When value={v.createTime} />
                  <span className="min-w-0 truncate">{v.createdBy === "import" ? t("channelVersions.import") : v.createdBy && t("channelVersions.by", { name: v.createdBy === me.userId ? (me.name ?? v.createdBy) : v.createdBy })}</span>
                </span>
              </span>
              {v.problem && <span className="ml-auto text-xs text-destructive">{t("channelVersions.unreadable")}</span>}
              {me.admin && !v.live && !v.problem && (
                <Button size="sm" variant="ghost" aria-label={`${t("channelVersions.rollback")} v${v.version}`} onClick={() => setTarget(v)}>
                  <History />
                  {t("channelVersions.rollback")}
                </Button>
              )}
            </ListItem>
          ))}
        </List>
      )}
      {target && (
        <ConfirmDialog
          open
          tone="default"
          onOpenChange={(open) => !open && setTarget(undefined)}
          title={t("channelVersions.rollbackTitle", { version: target.version })}
          description={t("channelVersions.rollbackConfirm", { app: app.name, version: target.version })}
          confirmLabel={t("channelVersions.rollback")}
          done={t("channelVersions.rolledBack", { version: target.version })}
          onConfirm={() => api.post(channelPath(app.appId, channel, ":rollback"), { version: target.version })}
        >
          <DiffView before={lines(live)} after={lines(target)} />
        </ConfirmDialog>
      )}
    </Section>
  );
}
