import { CheckList } from "@luminyra/console/check-list";
import { CopyButton } from "@luminyra/console/copy-button";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { useAction } from "@luminyra/console/lib/use-action";
import { Section } from "@luminyra/console/section";
import { Segmented } from "@luminyra/console/segmented";
import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { TagInput } from "@luminyra/console/tag-input";
import { Button } from "@luminyra/console/ui/button";
import { Field, FieldDescription, FieldError, FieldLabel } from "@luminyra/console/ui/field";
import { Input } from "@luminyra/console/ui/input";
import { Spinner } from "@luminyra/console/ui/spinner";
import { Switch } from "@luminyra/console/ui/switch";
import { Textarea } from "@luminyra/console/ui/textarea";
import { ChevronRight, KeyRound, Plus, RefreshCw, Trash2 } from "lucide-react";
import { type ReactNode, useEffect, useId, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

import { api, type App, type Channel, channelPath, type ChannelSettings } from "@/lib/api";
import { again, changedFrom, type Draft, draftOf, type Field as FormField, fieldsOf, formOf, groupName, type Mistake, mistakes, saveOf, settingKey, signingSecret } from "@/lib/channel-form";

// useSettingName names a setting of a channel in the console's language, by
// its whole name, such as groups.ops.url.
export function useSettingName(channel: Channel) {
  const { t, i18n } = useTranslation();
  const form = formOf(channel);
  return (name: string) => {
    const setting = form.settings.find((s) => s.name === name || (s.name.includes("*") && name.startsWith("groups.") && name.endsWith(s.name.slice(s.name.lastIndexOf(".")))));
    if (!setting) return name;
    const key = keyOf(channel, setting.name, i18n.exists);
    const group = setting.name.includes("*") ? `${name.slice(7, name.lastIndexOf("."))} ` : "";
    const part = form.parts?.find((p) => name.startsWith(`${p}.`));
    return `${group}${part ? `${t(`part.${part}` as "part.smtp")} ` : ""}${key ? t(`setting.${key}` as "setting.email.addr") : name}`;
  };
}

const keyOf = (channel: Channel, setting: string, exists: (key: string) => boolean) => {
  const [group, name] = settingKey(channel, setting);
  return [`${group}.${name}`, `common.${name}`].find((k) => exists(`setting.${k}`));
};

type Set = (change: Partial<Draft>) => void;

// SettingsForm sets a channel up or changes how it is. Secrets are written and
// never read: one that is saved shows how it ends, and stays until it is
// replaced, removed, or would go to another server.
export function SettingsForm({ app, channel, saved, admin, onDirty }: { app: App; channel: Channel; saved: ChannelSettings | null; admin: boolean; onDirty: (dirty: boolean) => void }) {
  const { t } = useTranslation();
  const form = formOf(channel);
  const [draft, setDraft] = useState(() => draftOf(form, saved ?? undefined));
  const [tried, setTried] = useState(false);
  const box = useRef<HTMLFormElement>(null);
  const before = saved ?? undefined;
  const wrong = mistakes(form, draft, before);
  const dirty = changedFrom(form, draft, before);
  useEffect(() => onDirty(dirty), [dirty, onDirty]);
  const set: Set = (change) => setDraft((d) => ({ ...d, ...change }));
  const save = useAction({
    mutationFn: () => api.put<ChannelSettings>(channelPath(app.appId, channel), { revision: saved?.revision ?? "0", enabled: saved ? !!saved.enabled : true, ...saveOf(form, draft) }),
    meta: { inline: true },
    onSuccess: () => toast.success(t("channelForm.saved")),
  });
  // Who may only read sees what is set.
  const fields = fieldsOf(form, draft).filter((f) => f.kind !== "unseen" && (admin || draft.values[f.name] || draft.kept.includes(f.name)));
  const render = (f: FormField) => (
    <SettingField key={f.name} channel={channel} field={f} draft={draft} set={set} hint={saved?.secretHints?.[f.name]} mistake={tried || (wrong[f.name] === "again" && !draft.secrets[f.name]) ? wrong[f.name] : undefined} stale={again(form, draft, before, f.name)} readOnly={!admin} />
  );
  // A part in turn: what it needs, and what few change.
  const block = (list: FormField[]) => (
    <>
      {list.filter((f) => !f.more).map(render)}
      <More open={list.some((f) => f.more && (draft.values[f.name] || (tried && wrong[f.name])))}>{list.filter((f) => f.more).map(render)}</More>
    </>
  );
  return (
    <Section title={t("channelForm.title")} description={admin ? t("channelForm.hint") : t("channels.viewerHint")}>
      <form
        ref={box}
        noValidate
        className="flex flex-col gap-5"
        onSubmit={(e) => {
          e.preventDefault();
          setTried(true);
          if (Object.keys(wrong).length === 0) save.mutate();
          else requestAnimationFrame(() => box.current?.querySelector<HTMLElement>("[aria-invalid=true]")?.focus());
        }}
      >
        {form.pick === "one" && (
          <Field>
            <span className="text-sm font-medium" id="provider">{t("channelForm.provider")}</span>
            {admin ? (
              <Segmented label={t("channelForm.provider")} className="w-fit!" value={draft.parts[0]} onChange={(p) => set({ parts: [p] })} items={(form.parts ?? []).map((p) => ({ value: p, label: t(`part.${p}` as "part.aliyun") }))} />
            ) : (
              <span className="text-sm">{t(`part.${draft.parts[0]}` as "part.aliyun")}</span>
            )}
            <FieldDescription>{t(`partHint.${draft.parts[0]}` as "partHint.aliyun")}</FieldDescription>
          </Field>
        )}
        {form.pick === "any" && admin && (
          <Field data-invalid={tried && !!wrong.parts}>
            <span className="text-sm font-medium">{t("channelForm.parts")}</span>
            <CheckList value={draft.parts} onChange={(parts) => set({ parts })} items={(form.parts ?? []).map((p) => ({ value: p, label: t(`part.${p}` as "part.apns"), hint: t(`partHint.${p}` as "partHint.apns") }))} />
            {tried && wrong.parts && <FieldError>{t(`mistake.${wrong.parts}`)}</FieldError>}
          </Field>
        )}
        {form.pick === "any"
          ? form.parts!.filter((p) => draft.parts.includes(p)).map((p) => (
              <Part key={p} title={t(`part.${p}` as "part.apns")}>
                {p === "groups" ? <Groups draft={draft} set={set} fields={fields.filter((f) => f.in === p)} render={render} mistake={tried ? wrong.groups : undefined} readOnly={!admin} /> : block(fields.filter((f) => f.in === p))}
              </Part>
            ))
          : block(fields.filter((f) => f.in !== ""))}
        {block(fields.filter((f) => f.in === ""))}
        <ErrorAlert error={save.error} />
        {admin && (
          <div className="flex flex-wrap items-center gap-2">
            <Button type="submit" disabled={save.isPending || !dirty}>
              {save.isPending && <Spinner />}
              {t(saved ? "channelForm.save" : "channelForm.first")}
            </Button>
            {dirty && saved && (
              <Button type="button" variant="ghost" onClick={() => { setDraft(draftOf(form, before)); setTried(false); save.reset(); }}>
                {t("channelForm.discard")}
              </Button>
            )}
            {saved && !saved.enabled && <span className="text-sm text-muted-foreground">{t("channelForm.off")}</span>}
          </div>
        )}
      </form>
    </Section>
  );
}

function Part({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section aria-label={title} className="flex flex-col gap-5 rounded-xl border p-4">
      <h3 className="text-sm font-semibold">{title}</h3>
      {children}
    </section>
  );
}

function More({ open, children }: { open: boolean; children: ReactNode[] }) {
  const { t } = useTranslation();
  if (children.length === 0) return null;
  return (
    <details open={open || undefined} className="group/more">
      <summary className="flex w-fit cursor-pointer items-center gap-1 rounded-sm text-sm text-muted-foreground outline-ring hover:text-foreground focus-visible:outline-2 [&::-webkit-details-marker]:hidden">
        <ChevronRight className="size-4 transition-transform group-open/more:rotate-90" aria-hidden="true" />
        {t("channelForm.more")}
      </summary>
      <div className="mt-4 flex flex-col gap-5">{children}</div>
    </details>
  );
}

// Groups are the robots of group chats, each by the name that backends give.
// A saved robot keeps its name: its address was sealed under it.
function Groups({ draft, set, fields, render, mistake, readOnly }: { draft: Draft; set: Set; fields: FormField[]; render: (f: FormField) => ReactNode; mistake?: Mistake; readOnly: boolean }) {
  const { t } = useTranslation();
  const [name, setName] = useState("");
  const [bad, setBad] = useState("");
  const id = useId();
  const add = () => {
    const next = name.trim();
    if (!groupName.test(next)) return setBad(t("channelForm.groupBad"));
    if (draft.groups.includes(next)) return setBad(t("channelForm.groupTwice"));
    set({ groups: [...draft.groups, next] });
    setName("");
    setBad("");
  };
  const problem = bad || (mistake && t(`mistake.${mistake}`));
  return (
    <>
      {draft.groups.map((g) => (
        <section key={g} aria-label={g} className="flex flex-col gap-4 border-b pb-5">
          <div className="flex min-h-8 items-center justify-between gap-3">
            <h4 className="truncate font-mono text-sm font-medium">{g}</h4>
            {!readOnly && (
              <Button type="button" size="icon-sm" variant="quietDanger" aria-label={t("channelForm.removeGroup", { name: g })} title={t("common.remove")} onClick={() => set({ groups: draft.groups.filter((x) => x !== g) })}>
                <Trash2 />
              </Button>
            )}
          </div>
          {fields.filter((f) => f.name.slice(7, f.name.lastIndexOf(".")) === g).map(render)}
        </section>
      ))}
      {!readOnly && (
        <Field data-invalid={!!problem}>
          <FieldLabel htmlFor={id}>{t("channelForm.groupName")}</FieldLabel>
          <div className="flex gap-2">
            <Input id={id} value={name} spellCheck={false} autoComplete="off" placeholder="ops" aria-invalid={!!problem} aria-describedby={`${id}-hint`} onChange={(e) => { setName(e.target.value); setBad(""); }} onKeyDown={(e) => { if (e.key === "Enter") { e.preventDefault(); add(); } }} />
            <Button type="button" variant="outline" onClick={add}>
              <Plus />
              {t("channelForm.addGroup")}
            </Button>
          </div>
          {problem && <FieldError>{problem}</FieldError>}
          <FieldDescription id={`${id}-hint`}>{t("channelForm.groupHint")}</FieldDescription>
        </Field>
      )}
    </>
  );
}

function SettingField({ channel, field: f, draft, set, hint, mistake, stale, readOnly }: { channel: Channel; field: FormField; draft: Draft; set: Set; hint?: string; mistake?: Mistake; stale: boolean; readOnly: boolean }) {
  const { t, i18n } = useTranslation();
  const id = useId();
  const key = keyOf(channel, f.setting, i18n.exists)!;
  const label = t(`setting.${key}` as "setting.email.addr");
  const about = i18n.exists(`settingHint.${key}`) ? t(`settingHint.${key}` as "settingHint.email.addr") : "";
  const value = draft.values[f.name] ?? "";
  const change = (v: string) => set({ values: { ...draft.values, [f.name]: v } });
  const common = { id, disabled: readOnly, "aria-invalid": !!mistake, "aria-describedby": [mistake && `${id}-error`, about && `${id}-hint`].filter(Boolean).join(" ") || undefined };
  const text = { ...common, spellCheck: false, autoComplete: "off", placeholder: readOnly ? undefined : f.example };
  if (f.kind === "switch") {
    return (
      <Field orientation="horizontal" className="justify-between">
        <FieldLabel htmlFor={id}>{label}</FieldLabel>
        <Switch id={id} disabled={readOnly} checked={value === "true"} onCheckedChange={(on) => change(on ? "true" : "")} />
      </Field>
    );
  }
  const control = () => {
    if (f.secret) return <Secret field={f} draft={draft} set={set} hint={hint} stale={stale} label={label} text={text} readOnly={readOnly} />;
    switch (f.kind) {
      case "choice":
        return <SelectDropdown {...common} value={value || (f.name === "security" ? f.choices![0] : "automatic")} onChange={(v) => change(v === "automatic" ? "" : v)} items={[...(f.name === "security" ? [] : [{ value: "automatic", label: t("channelForm.automatic") }]), ...f.choices!.map((c) => ({ value: c, label: t(`choice.${c}` as "choice.tls") }))]} />;
      case "list":
        return <TagInput {...common} value={value} onChange={change} mono placeholder={f.example} suggestions={readOnly ? [] : ["+86", "+852", "+65", "+1"].map((v) => ({ value: v }))} />;
      case "events":
        return <Events value={value} onChange={change} choices={f.choices!} readOnly={readOnly} />;
      default:
        return <Input {...text} value={value} onChange={(e) => change(e.target.value)} />;
    }
  };
  return (
    <Field data-invalid={!!mistake}>
      {f.kind === "events" ? <span className="text-sm font-medium">{label}</span> : (
        <FieldLabel htmlFor={id}>
          {label}
          {!f.required && f.kind !== "choice" && !readOnly && <span className="font-normal text-muted-foreground">{t("channelForm.optional")}</span>}
        </FieldLabel>
      )}
      {control()}
      {mistake && <FieldError id={`${id}-error`}>{t(`mistake.${mistake}`)}</FieldError>}
      {about && <FieldDescription id={`${id}-hint`}>{about}</FieldDescription>}
    </Field>
  );
}

// Events picks the event types that a webhook takes. A prefix such as inbox.*
// stands for all that it begins, and is written out once one of them changes.
function Events({ value, onChange, choices, readOnly }: { value: string; onChange: (v: string) => void; choices: string[]; readOnly: boolean }) {
  const { t } = useTranslation();
  const given = value.split(",").map((v) => v.trim()).filter(Boolean);
  const on = choices.filter((c) => given.some((g) => g === c || (g.endsWith("*") && c.startsWith(g.slice(0, -1)))));
  const word = (c: string) => t(`webhookEvent.${c.replace(".", "_")}` as "webhookEvent.inbox_created");
  if (readOnly) return <span className="text-sm">{on.map(word).join(t("common.listComma"))}</span>;
  return <CheckList value={on} onChange={(v) => onChange(v.join(", "))} items={choices.map((c) => ({ value: c, label: word(c), hint: c }))} />;
}

// Secret takes a new secret, or says that there is one.
function Secret({ field: f, draft, set, hint, stale, label, text, readOnly }: { field: FormField; draft: Draft; set: Set; hint?: string; stale: boolean; label: string; text: object & { id: string }; readOnly: boolean }) {
  const { t } = useTranslation();
  const typed = draft.secrets[f.name];
  const [replacing, setReplacing] = useState(false);
  const input = useRef<HTMLDivElement>(null);
  const kept = draft.kept.includes(f.name);
  const put = (v: string | undefined) => {
    const { [f.name]: _, ...rest } = draft.secrets;
    set({ secrets: v === undefined ? rest : { ...rest, [f.name]: v } });
  };
  const keep = (on: boolean) => set({ kept: on ? [...draft.kept, f.name] : draft.kept.filter((n) => n !== f.name) });
  if (hint && !stale && !replacing && typed === undefined) {
    return (
      <div className="flex min-h-10 flex-wrap items-center gap-x-3 gap-y-1 rounded-xl border bg-muted/40 px-3 py-1.5 text-sm">
        <KeyRound className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
        <span className="min-w-0 flex-1 break-all">{kept ? t("channelForm.kept", { hint }) : t("channelForm.removed")}</span>
        {!readOnly && (kept ? (
          <span className="-mr-1.5 flex">
            <Button type="button" size="sm" variant="ghost" aria-label={`${t("channelForm.replace")} ${label}`} onClick={() => { setReplacing(true); requestAnimationFrame(() => input.current?.querySelector<HTMLElement>("input,textarea")?.focus()); }}>{t("channelForm.replace")}</Button>
            {!f.required && <Button type="button" size="sm" variant="ghost" aria-label={`${t("channelForm.remove")} ${label}`} onClick={() => keep(false)}>{t("channelForm.remove")}</Button>}
          </span>
        ) : (
          <Button type="button" size="sm" variant="ghost" onClick={() => keep(true)}>{t("channelForm.restore")}</Button>
        ))}
      </div>
    );
  }
  const value = typed ?? "";
  // A webhook's secret is made here, and can be copied until it is saved.
  const shown = f.kind === "signing" || f.name.endsWith("url");
  return (
    <div ref={input} className="flex flex-col gap-2">
      {f.kind === "lines" ? (
        <Textarea {...text} rows={5} className="max-h-48 font-mono text-xs" value={value} onChange={(e) => put(e.target.value)} />
      ) : (
        <Input {...text} type={shown ? "text" : "password"} autoComplete={shown ? "off" : "new-password"} value={value} onChange={(e) => put(e.target.value)} />
      )}
      <div className="flex flex-wrap items-center gap-2 empty:hidden">
        {f.kind === "signing" && (
          <Button type="button" size="sm" variant="outline" onClick={() => put(signingSecret())}>
            <RefreshCw />
            {t("channelForm.generate")}
          </Button>
        )}
        {f.kind === "signing" && value && <CopyButton value={value} />}
        {hint && !stale && (
          <Button type="button" size="sm" variant="ghost" onClick={() => { put(undefined); setReplacing(false); }}>{t("channelForm.keep")}</Button>
        )}
      </div>
    </div>
  );
}
