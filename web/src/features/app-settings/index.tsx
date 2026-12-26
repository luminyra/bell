import { StatusPill } from "@luminyra/console/cells";
import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { CopyButton } from "@luminyra/console/copy-button";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { useAction } from "@luminyra/console/lib/use-action";
import { PageHeader } from "@luminyra/console/page-header";
import { Row, Settings } from "@luminyra/console/section";
import { Button } from "@luminyra/console/ui/button";
import { FieldError } from "@luminyra/console/ui/field";
import { Input } from "@luminyra/console/ui/input";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { Spinner } from "@luminyra/console/ui/spinner";
import { Switch } from "@luminyra/console/ui/switch";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { getRouteApi } from "@tanstack/react-router";
import { Plus, Trash2, TriangleAlert } from "lucide-react";
import { type ReactNode, useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

import { Raw } from "@/components/raw";
import { useSession } from "@/context/session";
import { api, type AppLimit, appPath, type AppSettings } from "@/lib/api";
import { groupName as categoryName } from "@/lib/channel-form";
import { appSettingsQuery } from "@/lib/queries";
import { qk } from "@/lib/query-keys";

import { Keys } from "./keys";
import { Language } from "./language";
import { badLimit, Limits } from "./limits";
import { WardKey } from "./ward-key";

const page = getRouteApi("/apps/$app/settings");

// AppSettingsPage is what bell keeps of an app, apart from its channels and
// templates.
export function AppSettingsPage() {
  const { t } = useTranslation();
  const { app } = page.useParams();
  const q = useQuery(appSettingsQuery(app));
  return (
    <>
      <PageHeader title={t("nav.pages.settings")} description={t("appSettings.description")} />
      <ErrorAlert error={q.error} />
      {q.isPending && <Skeleton className="h-96 rounded-xl" role="status" aria-label={t("common.loading")} />}
      {q.data && <Shown key={app} settings={q.data} />}
    </>
  );
}

type Change = Pick<AppSettings, "categories" | "limits"> & { enabled?: boolean; defaultLocale: string };

function Shown({ settings: s }: { settings: AppSettings }) {
  const { t } = useTranslation();
  const { me } = useSession();
  const queries = useQueryClient();
  const navigate = page.useNavigate();
  const id = s.app.appId;
  // Every save sends all of the settings, of the revision that is shown.
  const save = async (change: Partial<Change>) => {
    const next = await api.put<AppSettings>(appPath(id), { revision: s.revision, enabled: !!s.app.enabled, defaultLocale: s.app.defaultLocale || "en", categories: s.categories ?? [], limits: s.limits ?? [], ...change });
    queries.setQueryData(qk.appSettings(id), next);
  };
  const [stopping, setStopping] = useState(false);
  const start = useAction({ mutationFn: () => save({ enabled: true }), onSuccess: () => toast.success(t("appSettings.turnedOn")) });
  return (
    <div className="flex flex-col gap-5">
      {s.app.problem && <Unreadable problem={s.app.problem} stopped={!!s.app.stopped} onSave={me.admin ? () => save({}) : undefined} />}
      <Settings>
        <Row title={t("appSettings.id")}>
          <span className="flex min-w-0 items-center gap-1 text-sm">
            <code className="min-w-0 break-all">{id}</code>
            <CopyButton value={id} compact />
          </span>
        </Row>
        <Row title={t("appSettings.status")} description={t("appSettings.statusHint")}>
          <span className="flex flex-wrap items-center gap-3">
            <StatusPill tone={s.app.enabled ? "ok" : "warn"}>{t(s.app.enabled ? "appSettings.on" : "appSettings.off")}</StatusPill>
            {me.admin && (
              <Button size="sm" variant="outline" disabled={start.isPending} onClick={() => (s.app.enabled ? setStopping(true) : start.mutate())}>{t(s.app.enabled ? "appSettings.turnOff" : "appSettings.turnOn")}</Button>
            )}
          </span>
        </Row>
        <Edited key={`language ${s.app.defaultLocale}`} title={t("appSettings.language")} description={t("appSettings.languageHint")} value={s.app.defaultLocale} onSave={(defaultLocale) => save({ defaultLocale })}>
          {(value, set) => <Language title={t("appSettings.language")} disabled={!me.admin} value={value} onChange={set} />}
        </Edited>
        <Edited key={`categories ${JSON.stringify(s.categories)}`} title={t("appSettings.categories")} description={t("appSettings.categoriesHint")} value={s.categories ?? []} onSave={(categories) => save({ categories })}>
          {(value, set) => <Categories app={s} value={value} onChange={set} readOnly={!me.admin} />}
        </Edited>
        <Edited key={`limits ${JSON.stringify(s.limits)}`} title={t("appSettings.limits")} description={t("appSettings.limitsHint")} value={s.limits ?? []} check={(l: AppLimit[]) => !l.some(badLimit)} onSave={(limits) => save({ limits })}>
          {(value, set) => <Limits value={value} onChange={set} readOnly={!me.admin} />}
        </Edited>
      </Settings>
      {s.app.operators ? <NoKeys /> : <Keys app={id} />}
      <Settings>
        <WardKey settings={s} />
      </Settings>
      {me.admin && (
        <Settings>
          <Row title={t("appSettings.delete")} description={t("appSettings.deleteHint")}>
            <ConfirmDialog
              trigger={<Button size="sm" variant="destructive"><Trash2 />{t("appSettings.delete")}</Button>}
              title={t("appSettings.deleteTitle", { name: s.app.name })}
              description={t("appSettings.deleteConfirm")}
              done={t("appSettings.deleted")}
              onConfirm={async () => {
                await api.del(appPath(id));
                void navigate({ to: "/" });
              }}
            />
          </Row>
        </Settings>
      )}
      <ConfirmDialog open={stopping} onOpenChange={setStopping} title={t("appSettings.turnOffTitle", { name: s.app.name })} description={t("appSettings.statusHint")} confirmLabel={t("appSettings.turnOff")} done={t("appSettings.turnedOff")} onConfirm={() => save({ enabled: false })} />
    </div>
  );
}

// NoKeys says why the app that operators sign in to has no keys.
function NoKeys() {
  const { t } = useTranslation();
  return (
    <Settings>
      <Row title={t("appSettings.keys")}>
        <p className="text-sm text-pretty text-muted-foreground">{t("appSettings.operators")}</p>
      </Row>
    </Settings>
  );
}

// Unreadable says that the database has settings that bell cannot read, and
// what it does meanwhile. Saving writes over them with what is shown below.
function Unreadable({ problem, stopped, onSave }: { problem: string; stopped: boolean; onSave?: () => Promise<unknown> }) {
  const { t } = useTranslation();
  return (
    <section aria-label={t("appSettings.problem")} className="flex gap-3 rounded-xl border border-destructive/30 bg-destructive/5 px-4 py-4 text-sm sm:px-5">
      <TriangleAlert className="mt-0.5 size-4 shrink-0 text-destructive" aria-hidden="true" />
      <div className="flex min-w-0 flex-1 flex-col items-start gap-2">
        <p className="text-pretty">
          <span className="font-medium">{t("appSettings.problem")}</span> {t(stopped ? "appSettings.stopped" : "appSettings.kept")}
        </p>
        <Raw>{problem}</Raw>
        {onSave && (
          <ConfirmDialog
            trigger={<Button size="sm" variant="outline">{t("appSettings.repair")}</Button>}
            tone="default"
            title={t("appSettings.repairTitle")}
            description={t(stopped ? "appSettings.repairEmpty" : "appSettings.repairKept")}
            confirmLabel={t("common.save")}
            done={t("common.saved")}
            onConfirm={onSave}
          />
        )}
      </div>
    </section>
  );
}

// Edited is a row that is saved for itself once it changed.
function Edited<T>({ title, description, value, check, onSave, children }: { title: string; description: string; value: T; check?: (v: T) => boolean; onSave: (v: T) => Promise<unknown>; children: (value: T, set: (v: T) => void) => ReactNode }) {
  const { t } = useTranslation();
  const [now, setNow] = useState(value);
  const save = useAction({ mutationFn: () => onSave(now), meta: { inline: true }, onSuccess: () => toast.success(t("common.saved")) });
  const dirty = JSON.stringify(now) !== JSON.stringify(value);
  return (
    <Row title={title} description={description}>
      <form className="flex flex-col gap-4" onSubmit={(e) => { e.preventDefault(); if (!check || check(now)) save.mutate(); }}>
        {children(now, setNow)}
        <ErrorAlert error={save.error} />
        {dirty && (
          <div className="flex items-center gap-2">
            <Button type="submit" disabled={save.isPending || (check && !check(now))}>
              {save.isPending && <Spinner />}
              {t("common.save")}
            </Button>
            <Button type="button" variant="ghost" onClick={() => { setNow(value); save.reset(); }}>{t("common.discard")}</Button>
          </div>
        )}
      </form>
    </Row>
  );
}

// Categories are those that come with bell, which an app may make required or
// not, and the app's own.
function Categories({ app, value, onChange, readOnly }: { app: AppSettings; value: NonNullable<AppSettings["categories"]>; onChange: (v: NonNullable<AppSettings["categories"]>) => void; readOnly: boolean }) {
  const { t } = useTranslation();
  const [name, setName] = useState("");
  const [bad, setBad] = useState("");
  const id = useId();
  const builtin = (app.app.categories ?? []).filter((c) => c.builtin);
  const rows = [...builtin.map((c) => ({ ...c, required: value.find((x) => x.name === c.name)?.required ?? c.required })), ...value.filter((c) => !builtin.some((b) => b.name === c.name)).map((c) => ({ ...c, builtin: false }))];
  const put = (name: string, required: boolean) => onChange([...value.filter((c) => c.name !== name), { name, required }].sort((a, b) => a.name.localeCompare(b.name)));
  const add = () => {
    const next = name.trim();
    if (!categoryName.test(next)) return setBad(t("appSettings.categoryBad"));
    if (rows.some((r) => r.name === next)) return setBad(t("appSettings.categoryTwice"));
    put(next, false);
    setName("");
    setBad("");
  };
  return (
    <>
      <ul className="divide-y rounded-xl border">
        {rows.map((c) => (
          <li key={c.name} className="flex min-h-11 items-center gap-3 px-3 py-1.5 text-sm">
            <span className="flex min-w-0 flex-1 flex-wrap items-baseline gap-x-2">
              <span className="font-mono break-all">{c.name}</span>
              {c.builtin && <span className="text-xs text-muted-foreground">{t("appSettings.builtin")}</span>}
            </span>
            {/* Sign-in codes are in security, which nobody can opt out of. */}
            <label className="flex items-center gap-2 text-xs text-muted-foreground">
              {t("appSettings.required")}
              <Switch size="sm" aria-label={`${c.name}: ${t("appSettings.required")}`} disabled={readOnly || c.name === "security"} checked={!!c.required} onCheckedChange={(on) => put(c.name, on)} />
            </label>
            {!readOnly && (
              <Button type="button" size="icon-sm" variant="quietDanger" className={c.builtin ? "invisible" : undefined} disabled={c.builtin} aria-label={t("appSettings.removeCategory", { name: c.name })} onClick={() => onChange(value.filter((x) => x.name !== c.name))}>
                <Trash2 />
              </Button>
            )}
          </li>
        ))}
      </ul>
      {!readOnly && (
        <div className="flex flex-col gap-2">
          <div className="flex gap-2">
            <Input id={id} aria-label={t("appSettings.categoryName")} placeholder={t("appSettings.newCategory")} spellCheck={false} autoComplete="off" aria-invalid={!!bad} aria-describedby={bad ? `${id}-error` : undefined} value={name} onChange={(e) => { setName(e.target.value); setBad(""); }} onKeyDown={(e) => { if (e.key === "Enter") { e.preventDefault(); add(); } }} />
            <Button type="button" variant="outline" onClick={add}><Plus />{t("common.add")}</Button>
          </div>
          {bad && <FieldError id={`${id}-error`}>{bad}</FieldError>}
        </div>
      )}
    </>
  );
}
