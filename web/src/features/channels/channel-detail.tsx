import { StatusPill } from "@luminyra/console/cells";
import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { DetailError, DetailHeader, DetailHeaderSkeleton } from "@luminyra/console/detail-header";
import { RowMenu } from "@luminyra/console/row-menu";
import { Section } from "@luminyra/console/section";
import { Button } from "@luminyra/console/ui/button";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { When } from "@luminyra/console/when";
import { Unsaved } from "@luminyra/console/unsaved";
import { useMutation, useQuery } from "@tanstack/react-query";
import { getRouteApi, Link } from "@tanstack/react-router";
import { FlaskConical, Power, Trash2 } from "lucide-react";
import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

import { ChannelTile, useChannelName } from "@/components/labels";
import { Missing } from "@/components/missing";
import { useSession } from "@/context/session";
import { useApps } from "@/hooks/use-apps";
import { api, type App, type Channel, channelPath, type ChannelSettings, type ChannelStatus } from "@/lib/api";
import { channelNames, channelOf } from "@/lib/channel-form";
import { int, share } from "@/lib/format";
import { channelQuery, channelsQuery } from "@/lib/queries";
import { rate } from "@/lib/spans";

import { AppOff, tones, useSetup } from ".";
import { Broken } from "./broken";
import { SettingsForm } from "./settings-form";
import { TestDialog } from "./test-dialog";
import { Versions } from "./versions";

const page = getRouteApi("/apps/$app/channels/$channel");

// ChannelDetail is a channel of an app: how it is set up, how it does, and
// the versions of its settings; or, for one not set up, the form that does.
export function ChannelDetail() {
  const { t } = useTranslation();
  const params = page.useParams();
  const apps = useApps();
  const app = apps.data?.find((a) => a.appId === params.app);
  const known = channelNames.includes(params.channel);
  const channel = channelOf(params.channel);
  const q = useQuery({ ...channelQuery(params.app, channel), enabled: known });
  const status = useQuery({ ...channelsQuery(params.app), refetchInterval: 60_000 });
  const name = useChannelName()(channel);
  const missing = (title: string, why: string) => <Missing title={title} link={<Link to="/apps/$app/channels" params={{ app: params.app }} />} to={t("missing.toChannels")}>{why}</Missing>;
  if (!known) return missing(t("missing.channel"), t("missing.channelHint", { name: params.channel }));
  const error = q.error ?? (status.data ? null : status.error) ?? (app ? null : apps.error);
  if (error) return <DetailError name={name} error={error} />;
  const now = status.data?.find((c) => c.channel === channel);
  // bell lists every channel that the app may have, set up or not.
  if (app && status.data && !now && q.data === null) return missing(t("missing.notOffered", { channel: name }), t(app.operators ? "missing.notOfferedOperators" : "missing.notOfferedHint", { app: app.name }));
  if (!app || q.data === undefined || !now) {
    return (
      <>
        <DetailHeaderSkeleton name={name} />
        <Skeleton className="h-96 rounded-xl" />
      </>
    );
  }
  return <Shown key={`${app.appId} ${channel}`} app={app} channel={channel} saved={q.data} status={now} />;
}

function Shown({ app, channel, saved, status }: { app: App; channel: Channel; saved: ChannelSettings | null; status: ChannelStatus }) {
  const { t } = useTranslation();
  const { me } = useSession();
  const navigate = page.useNavigate();
  const name = useChannelName()(channel);
  const setup = useSetup(status);
  const [testing, setTesting] = useState(false);
  const [stopping, setStopping] = useState(false);
  const [dirty, setDirty] = useState(false);
  const gone = useRef(false);
  const turn = (on: boolean) => api.post(channelPath(app.appId, channel, on ? ":enable" : ":disable"));
  const start = useMutation({ mutationFn: () => turn(true), onSuccess: () => toast.success(t("channels.turnedOn", { channel: name })) });
  const [sent, failed] = [int(status.sent), int(status.failed)];
  const state = !saved ? "CHANNEL_SETUP_ABSENT" : saved.enabled ? "CHANNEL_SETUP_ON" : "CHANNEL_SETUP_DISABLED";
  return (
    <>
      <DetailHeader
        name={name}
        avatar={<ChannelTile channel={channel} off={!saved?.enabled} className="size-12 rounded-xl [&_svg]:size-6" />}
        label={t("channels.aboutLabel")}
        status={<StatusPill tone={saved?.problem ? "bad" : tones[state]}>{t(saved?.problem ? "channels.attention" : `channels.setup.${state}`)}</StatusPill>}
        about={t(`channels.about.${channel}`)}
        facts={
          saved
            ? [...setup, [t("channels.rate"), share(rate({ sent, failed }))], [t("channels.lastSent"), <When key="sent" value={status.lastSentTime} ago />], [t("channels.updated"), <When key="updated" value={saved.updateTime} ago />]]
            : []
        }
        factsClassName={saved ? undefined : "hidden"}
        actions={
          me.admin && saved ? (
            <>
              <Button size="sm" variant="outline" onClick={() => setTesting(true)}>
                <FlaskConical />
                {t("channels.test")}
              </Button>
              <Button size="sm" variant="outline" disabled={start.isPending} onClick={() => (saved.enabled ? setStopping(true) : start.mutate())}>
                <Power />
                {t(saved.enabled ? "channels.turnOff" : "channels.turnOn")}
              </Button>
              <RowMenu
                name={name}
                danger={{
                  label: t("channels.delete"),
                  icon: <Trash2 />,
                  confirm: t("channels.deleteConfirm"),
                  onSelect: async () => {
                    await api.del(channelPath(app.appId, channel));
                    gone.current = true;
                    void navigate({ to: "/apps/$app/channels", params: { app: app.appId } });
                  },
                }}
              />
            </>
          ) : undefined
        }
      />
      <Unsaved dirty={dirty} saved={gone} />
      <div className="mb-5 flex flex-col gap-5 empty:hidden">
        {(!app.enabled || app.problem) && <AppOff app={app} />}
        {saved?.problem && <Broken problem={saved.problem} version={saved.version} inUse={status.versionInUse} />}
      </div>
      {channel === "CHANNEL_INBOX" ? (
        <Section title={t("channelForm.title")}>
          <p className="text-sm text-muted-foreground">{t("channels.inboxHint")}</p>
          {!saved && me.admin && <SetUpInbox app={app} />}
        </Section>
      ) : (
        <div className="grid items-start gap-5 xl:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)]">
          {/* A save, here or elsewhere, makes what was typed old. */}
          <SettingsForm key={saved?.version ?? 0} app={app} channel={channel} saved={saved} admin={!!me.admin} onDirty={setDirty} />
          {saved && <Versions app={app} channel={channel} />}
        </div>
      )}
      {testing && <TestDialog app={app} channel={channel} providers={status.providers} groups={status.groups} people={status.people} dirty={dirty} onClose={() => setTesting(false)} />}
      <ConfirmDialog
        open={stopping}
        onOpenChange={setStopping}
        title={t("channels.turnOffTitle", { channel: name })}
        description={t("channels.turnOffConfirm", { app: app.name })}
        confirmLabel={t("channels.turnOff")}
        done={t("channels.turnedOff", { channel: name })}
        onConfirm={() => turn(false)}
      />
    </>
  );
}

// SetUpInbox brings back an inbox that was deleted.
function SetUpInbox({ app }: { app: App }) {
  const { t } = useTranslation();
  const add = useMutation({ mutationFn: () => api.put(channelPath(app.appId, "CHANNEL_INBOX"), { revision: "0", enabled: true }), onSuccess: () => toast.success(t("common.saved")) });
  return <Button className="self-start" disabled={add.isPending} onClick={() => add.mutate()}>{t("channels.turnOn")}</Button>;
}
