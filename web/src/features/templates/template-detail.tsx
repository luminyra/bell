import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { DetailHeader } from "@luminyra/console/detail-header";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { PageHeader } from "@luminyra/console/page-header";
import { Segmented } from "@luminyra/console/segmented";
import { Badge } from "@luminyra/console/ui/badge";
import { Button } from "@luminyra/console/ui/button";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { Spinner } from "@luminyra/console/ui/spinner";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { getRouteApi, Link, useBlocker } from "@tanstack/react-router";
import { FileText, FlaskConical, Pencil, Rocket, Save } from "lucide-react";
import { type ReactNode, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

import { When } from "@luminyra/console/when";
import { DiffView } from "@/components/diff-view";
import { useChannelName } from "@/components/labels";
import { Missing } from "@/components/missing";
import { useSession } from "@/context/session";
import { useApps } from "@/hooks/use-apps";
import { DeliveryEditor } from "@/features/templates/delivery-editor";
import { PreviewPane } from "@/features/templates/preview-pane";
import { Problems } from "@/features/templates/problems";
import { TestDialog } from "@/features/templates/test-dialog";
import { TextsEditor } from "@/features/templates/texts-editor";
import { Versions } from "@/features/templates/versions";
import { Way } from "@/features/templates/way";
import { useDebounced } from "@/hooks/use-debounced";
import { api, ApiError, type App, appPath, type Channel, type ConfiguredTemplate, type Template, type TemplateContent, templatePath } from "@/lib/api";
import { configuredQuery, templateQuery, versionQuery } from "@/lib/queries";
import { qk } from "@/lib/query-keys";
import { placeholders, reachable, render, sameContent, testableOf } from "@/lib/template";

const page = getRouteApi("/apps/$app/templates/$name");

// TemplateDetail is one template: the app's own in the database with its
// editor and versions, or that of the configuration, to read and to start
// from.
export function TemplateDetail() {
  const { t } = useTranslation();
  const { app: id, name } = page.useParams();
  const apps = useApps();
  const app = apps.data?.find((a) => a.appId === id);
  const own = useQuery(templateQuery(id, name));
  const configured = useQuery(configuredQuery);
  const same = configured.data?.find((c) => c.name === name);
  const missing = own.error instanceof ApiError && own.error.status === 404;
  if ((own.isError && !missing) || configured.isError) return <Failed name={name} error={own.isError && !missing ? own.error : configured.error} />;
  if (!app && apps.error) return <Failed name={name} error={apps.error} />;
  if (own.isPending || configured.isPending || !app) {
    return (
      <div role="status">
        <PageHeader title={name} />
        <Skeleton className="h-96 rounded-xl" />
      </div>
    );
  }
  if (own.data) return <Own key={`${id} ${name}`} app={app} template={own.data} configured={same} />;
  if (same) return <Configured key={`${id} ${name}`} app={app} template={same} />;
  return <Missing title={t("missing.template")} link={<Link to="/apps/$app/templates" params={{ app: id }} />} to={t("missing.toTemplates")}>{t("templates.missing", { name })}</Missing>;
}

function Failed({ name, error }: { name: string; error: Error | string | null }) {
  return (
    <>
      <PageHeader title={name} />
      <ErrorAlert error={error} />
    </>
  );
}

// Words shows the parts of a content beside what they look like. The
// channel and locale picked over the texts are those of the preview.
function Words({ app, name, content, onChange, locale, setLocale, channel, setChannel, data, setData, known }: { app: App; name: string; content: TemplateContent; onChange?: (c: TemplateContent) => void; locale: string; setLocale: (l: string) => void; channel?: Channel; setChannel: (c: Channel) => void; data: Record<string, string>; setData: (d: Record<string, string>) => void; known?: string[] }) {
  return (
    <div className="grid grid-cols-1 items-start gap-5 xl:grid-cols-[minmax(0,1.15fr)_minmax(0,1fr)] xl:grid-rows-[auto_1fr]">
      <TextsEditor app={app} content={content} onChange={onChange} locale={locale} onLocale={setLocale} channel={channel} onChannel={setChannel} />
      <PreviewPane app={app.appId} name={name} content={useDebounced(content)} locale={locale} channel={channel} data={data} onData={setData} known={known} className="xl:sticky xl:top-20 xl:row-span-2" />
      <DeliveryEditor app={app} content={content} onChange={onChange} />
    </div>
  );
}

// useFacts is what a template is for and where it goes.
function useFacts(content: TemplateContent): [string, ReactNode][] {
  const { t } = useTranslation();
  const channelName = useChannelName();
  return [
    [t("fields.category"), content.category],
    [t("fields.channels"), reachable(content).map(channelName).join(t("templates.comma"))],
  ];
}

// useWords is what one looks at: a locale, a channel that the content
// still has, and sample data, each value its own name until typed over.
function useWords(app: App, content: TemplateContent) {
  const [locale, setLocale] = useState(app.defaultLocale);
  const [picked, setChannel] = useState<Channel>();
  const [typed, setData] = useState<Record<string, string>>({});
  const all = reachable(content);
  const channel = picked && all.includes(picked) ? picked : all[0];
  const data = useMemo(() => Object.fromEntries(placeholders(content).map((k) => [k, typed[k] ?? k])), [content, typed]);
  return { locale, setLocale, channel, setChannel, data, setData: (d: Record<string, string>) => setData({ ...typed, ...d }) };
}

function Own({ app, template, configured }: { app: App; template: Template; configured?: ConfiguredTemplate }) {
  const { t } = useTranslation();
  const { me } = useSession();
  const { tab } = page.useSearch();
  const navigate = page.useNavigate();
  const client = useQueryClient();
  const { name } = template;
  // What the editor started from, and what it holds now.
  const [saved, setSaved] = useState(template);
  const [content, setContent] = useState<TemplateContent>(template.content ?? {});
  const dirty = !sameContent(content, saved.content);
  const take = (next: Template) => {
    setSaved(next);
    setContent(next.content ?? {});
  };
  // Someone else's change shows at once unless it would undo what is typed
  // here; then saving fails and says so.
  if (!dirty && BigInt(template.revision) > BigInt(saved.revision)) take(template);
  const words = useWords(app, content);
  const facts = useFacts(content);
  const [testing, setTesting] = useState(false);
  const save = useMutation({
    mutationFn: () => api.put<Template>(templatePath(app.appId, name), { revision: saved.revision, content }),
    meta: { inline: true, invalidates: [["templates"], ["audit"]] },
    onSuccess: (next) => {
      setSaved(next);
      client.setQueryData(qk.template(app.appId, name), next);
      toast.success(t("templates.saved"));
    },
  });
  const reload = useMutation({ mutationFn: () => client.fetchQuery({ ...templateQuery(app.appId, name), staleTime: 0 }), meta: { invalidates: false }, onSuccess: (next) => { take(next); save.reset(); } });
  const conflict = save.error instanceof ApiError && save.error.reason === "BELL_TEMPLATE_CHANGED";
  const leaving = useBlocker({ shouldBlockFn: ({ current, next }) => dirty && current.pathname !== next.pathname, enableBeforeUnload: () => dirty, withResolver: true });
  const live = template.liveVersion ?? 0;
  const running = useQuery(versionQuery(app.appId, name, live));
  // Whether the draft is what is live already.
  const published = live > 0 && running.data?.revision === saved.revision;
  const problems = saved.problems ?? [];
  const tests = testableOf(saved.content ?? {});
  return (
    <>
      <DetailHeader
        name={name}
        icon={FileText}
        label={t("templates.about")}
        facts={[...facts, [t("templates.updated"), <When key="updated" value={saved.updateTime} ago />]]}
        status={
          <>
            {live ? <Badge variant="success">{t("templates.live", { version: live })}</Badge> : <Badge variant="outline">{t("templates.draft")}</Badge>}
            {dirty ? <Badge variant="warning">{t("templates.unsaved")}</Badge> : live > 0 && running.data && !published && <Badge variant="outline">{t("templates.unpublished")}</Badge>}
            <span>{live ? t("templates.liveHint") : t(configured ? "templates.draftOverConfigured" : "templates.draftHint")}</span>
          </>
        }
        actions={
          me.admin && (
            <>
              <Button variant="outline" disabled={tests.length === 0} onClick={() => setTesting(true)}>
                <FlaskConical />
                {t("templates.test")}
              </Button>
              <Button variant="outline" disabled={!dirty || save.isPending} onClick={() => save.mutate()}>
                {save.isPending ? <Spinner /> : <Save />}
                {t("templates.save")}
              </Button>
              <Publish app={app} template={saved} live={live} configured={configured} disabled={dirty || published || save.isPending || problems.length > 0} />
            </>
          )
        }
      />
      <Segmented
        className="mb-6"
        label={t("templates.view")}
        value={tab ?? "edit"}
        onChange={(v) => void navigate({ to: "/apps/$app/templates/$name", params: { app: app.appId, name }, search: v === "versions" ? { tab: "versions" } : {}, replace: true })}
        items={[{ value: "edit", label: t(me.admin ? "templates.edit" : "templates.look") }, { value: "versions", label: t("templates.versions") }]}
      />
      {save.error && (
        <div className="mb-6 flex flex-col items-start gap-3">
          <ErrorAlert error={save.error} />
          {conflict && (
            <Button size="sm" variant="outline" disabled={reload.isPending} onClick={() => reload.mutate()}>
              {t("templates.reload")}
            </Button>
          )}
        </div>
      )}
      {!dirty && problems.length > 0 && <Problems title={t("templates.problems")} items={problems} />}
      <Way app={app} name={name} content={content} />
      {tab === "versions" ? <Versions app={app} template={saved} live={live} configured={configured} /> : <Words app={app} name={name} content={content} onChange={me.admin ? setContent : undefined} known={dirty ? undefined : problems} {...words} />}
      {me.admin && <TestDialog app={app} template={saved} live={live} dirty={dirty} channels={tests} channel={words.channel} locale={words.locale} data={words.data} open={testing} onOpenChange={setTesting} />}
      <ConfirmDialog
        open={leaving.status === "blocked"}
        onOpenChange={(open) => !open && leaving.reset?.()}
        title={t("templates.leaveTitle")}
        description={t("templates.leave")}
        confirmLabel={t("templates.leaveConfirm")}
        done={null}
        onConfirm={async () => leaving.proceed?.()}
      />
    </>
  );
}

// Publish makes the saved draft live, after showing what changes for the
// app's users.
function Publish({ app, template, live, configured, disabled }: { app: App; template: Template; live: number; configured?: ConfiguredTemplate; disabled: boolean }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [open, setOpen] = useState(false);
  const version = useQuery({ ...versionQuery(app.appId, template.name, live), enabled: open && live > 0 });
  const now = live ? version.data?.content : configured?.content;
  const before = useMemo(() => render(now, app.defaultLocale), [now, app.defaultLocale]);
  const after = useMemo(() => render(template.content, app.defaultLocale), [template.content, app.defaultLocale]);
  return (
    <ConfirmDialog
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
        // Someone may have changed the draft meanwhile, which refuses to
        // publish this one: the page then goes on from theirs.
        if (!next) void client.invalidateQueries({ queryKey: qk.template(app.appId, template.name) });
      }}
      trigger={
        <Button disabled={disabled}>
          <Rocket />
          {t("templates.publish")}
        </Button>
      }
      tone="default"
      title={t("templates.publishTitle", { name: template.name })}
      description={t(live ? "templates.publishConfirm" : configured ? "templates.publishOver" : "templates.publishFirst", { app: app.name })}
      confirmLabel={t("templates.publish")}
      done={t("templates.published")}
      onConfirm={() => api.post(templatePath(app.appId, template.name, ":publish"), { revision: template.revision })}
    >
      <ErrorAlert error={version.error} />
      {live && !version.data ? <Skeleton className="h-32" /> : <DiffView before={before} after={after} />}
    </ConfirmDialog>
  );
}

function Configured({ app, template }: { app: App; template: ConfiguredTemplate }) {
  const { t } = useTranslation();
  const { me } = useSession();
  const client = useQueryClient();
  const words = useWords(app, template.content);
  const facts = useFacts(template.content);
  const customize = useMutation({
    mutationFn: () => api.post<Template>(appPath(app.appId, "/templates"), { name: template.name, content: template.content }),
    meta: { invalidates: [["templates"], ["audit"]] },
    onSuccess: (made) => {
      client.setQueryData(qk.template(app.appId, template.name), made);
      toast.success(t("templates.customized"));
    },
  });
  const action: ReactNode = me.admin && !app.operators && (
    <Button disabled={customize.isPending} onClick={() => customize.mutate()}>
      {customize.isPending ? <Spinner /> : <Pencil />}
      {t("templates.customize")}
    </Button>
  );
  return (
    <>
      <DetailHeader name={template.name} icon={FileText} label={t("templates.about")} facts={facts} status={<Badge variant="outline">{t("templates.configured")}</Badge>} description={t(app.operators ? "templates.operators" : "templates.configuredHint", { app: app.name })} actions={action} />
      <Way app={app} name={template.name} content={template.content} />
      <Words app={app} name={template.name} content={template.content} {...words} />
    </>
  );
}
