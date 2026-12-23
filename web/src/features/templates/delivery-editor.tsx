import { Section } from "@luminyra/console/section";
import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { TagInput } from "@luminyra/console/tag-input";
import { Button } from "@luminyra/console/ui/button";
import { Field, FieldDescription, FieldLabel } from "@luminyra/console/ui/field";
import { Input } from "@luminyra/console/ui/input";
import { ArrowRight, X } from "lucide-react";
import { type ReactNode, useId } from "react";
import { useTranslation } from "react-i18next";

import { ChannelIcon, ChannelName, useChannelName } from "@/components/labels";
import { type App, type Channel, channels, type TemplateContent } from "@/lib/api";
import { splitList } from "@/lib/lines";
import { fallbackChoices, reachable, setChannels, setFallback } from "@/lib/template";

const none = "none";

// DeliveryEditor says where a template goes: its category, its channels
// and what follows each when it does not reach someone, and the templates
// of the providers that word messages themselves.
export function DeliveryEditor({ app, content, onChange }: { app: App; content: TemplateContent; onChange?: (c: TemplateContent) => void }) {
  const { t } = useTranslation();
  const id = useId();
  const name = useChannelName();
  const first = content.channels ?? [];
  const all = reachable(content);
  const rest = channels.filter((c) => !first.includes(c));
  const categories = app.categories ?? [];
  const next = new Map((content.fallbacks ?? []).map((f) => [f.channel, f.fallback]));
  return (
    <Section title={t("templates.delivery")} description={t("templates.deliveryHint")}>
      <Field>
        <FieldLabel htmlFor={`${id}-category`}>{t("fields.category")}</FieldLabel>
        {onChange ? (
          <SelectDropdown
            id={`${id}-category`}
            value={content.category ?? ""}
            onChange={(category) => onChange({ ...content, category })}
            items={[...categories.map((c) => ({ value: c.name, label: c.name, detail: c.required ? t("templates.required") : undefined })), ...(content.category && !categories.some((c) => c.name === content.category) ? [{ value: content.category, label: content.category }] : [])]}
          />
        ) : (
          <span className="text-sm">{content.category || "—"}</span>
        )}
      </Field>
      <div className="flex flex-col gap-2">
        <span className="text-sm font-medium">{t("fields.channels")}</span>
        <ul className="flex flex-col divide-y rounded-xl border">
          {all.map((c) => {
            const fallback = next.get(c);
            const choices = fallbackChoices(content, c, channels);
            return (
              <li key={c} className="flex min-h-12 flex-wrap items-center gap-x-3 gap-y-2 px-3 py-2 text-sm">
                <span className="flex min-w-0 flex-col">
                  <ChannelName channel={c} className="font-medium" />
                  {!first.includes(c) && <span className="pl-6 text-xs text-muted-foreground">{t("templates.asFallback")}</span>}
                </span>
                <span className="ml-auto flex items-center gap-2">
                  {onChange ? (
                    <>
                      <span className="text-xs whitespace-nowrap text-muted-foreground">{t("templates.otherwise")}</span>
                      <SelectDropdown size="sm" className="w-36" aria-label={t("templates.fallbackOf", { channel: name(c) })} value={fallback ?? none} onChange={(v) => onChange(setChannels(setFallback(content, c, v === none ? "" : (v as Channel)), first))} items={[{ value: none, label: t("templates.noFallback") }, ...choices.map((x) => ({ value: x, label: name(x) }))]} />
                      <Button size="icon-sm" variant="ghost" className={first.includes(c) ? undefined : "invisible"} aria-label={t("templates.removeChannel", { channel: name(c) })} onClick={() => onChange(setChannels(content, first.filter((x) => x !== c)))}>
                        <X />
                      </Button>
                    </>
                  ) : (
                    fallback && (
                      <span className="inline-flex items-center gap-2 text-muted-foreground">
                        <ArrowRight className="size-3.5" aria-hidden="true" />
                        {name(fallback)}
                      </span>
                    )
                  )}
                </span>
              </li>
            );
          })}
          {all.length === 0 && <li className="px-3 py-3 text-sm text-muted-foreground">{t("templates.noChannels")}</li>}
        </ul>
        {onChange && rest.length > 0 && (
          <div className="flex flex-wrap gap-1.5">
            {rest.map((c) => (
              <button key={c} type="button" className="inline-flex h-7 items-center gap-1.5 rounded-md border border-dashed px-2 text-xs text-muted-foreground outline-ring hover:border-solid hover:bg-muted hover:text-foreground focus-visible:outline-2" onClick={() => onChange(setChannels(content, [...first, c]))}>
                <ChannelIcon channel={c} className="size-3.5" />+ {name(c)}
              </button>
            ))}
          </div>
        )}
      </div>
      {all.includes("CHANNEL_SMS") && (onChange || content.sms?.template) && <Sms content={content} onChange={onChange} id={id} />}
      {all.includes("CHANNEL_WECHAT") && <Wechat content={content} onChange={onChange} id={id} />}
    </Section>
  );
}

function Group({ title, hint, children }: { title: string; hint: string; children: ReactNode }) {
  return (
    <fieldset className="flex flex-col gap-4 border-t pt-4">
      <legend className="sr-only">{title}</legend>
      <div>
        <p className="text-sm font-medium" aria-hidden="true">{title}</p>
        <p className="mt-0.5 text-sm text-muted-foreground">{hint}</p>
      </div>
      {children}
    </fieldset>
  );
}

type PartProps = { content: TemplateContent; onChange?: (c: TemplateContent) => void; id: string };

function Sms({ content, onChange, id }: PartProps) {
  const { t } = useTranslation();
  const sms = content.sms ?? {};
  const set = (next: NonNullable<TemplateContent["sms"]>) => onChange?.({ ...content, sms: next.template || next.params?.length ? next : null });
  return (
    <Group title={t("templates.sms")} hint={t("templates.smsHint")}>
      <Field>
        <FieldLabel htmlFor={`${id}-sms`}>{t("templates.providerTemplate")}</FieldLabel>
        <Input id={`${id}-sms`} readOnly={!onChange} spellCheck={false} placeholder="SMS_123456789" value={sms.template ?? ""} onChange={(e) => set({ ...sms, template: e.target.value })} />
      </Field>
      <Field>
        <FieldLabel htmlFor={`${id}-params`}>{t("templates.smsParams")}</FieldLabel>
        {onChange ? <TagInput id={`${id}-params`} mono value={(sms.params ?? []).join(", ")} onChange={(v) => set({ ...sms, params: splitList(v) })} /> : <span className="font-mono text-[13px]">{(sms.params ?? []).join(", ") || "—"}</span>}
        <FieldDescription>{t("templates.smsParamsHint")}</FieldDescription>
      </Field>
    </Group>
  );
}

function Wechat({ content, onChange, id }: PartProps) {
  const { t } = useTranslation();
  const wechat = content.wechat ?? {};
  const params = Object.entries(wechat.params ?? {});
  const set = (next: NonNullable<TemplateContent["wechat"]>) => onChange?.({ ...content, wechat: next.template || next.url || Object.keys(next.params ?? {}).length ? next : null });
  const setParams = (list: [string, string][]) => set({ ...wechat, params: Object.fromEntries(list) });
  return (
    <Group title={t("templates.wechat")} hint={t("templates.wechatHint")}>
      <Field>
        <FieldLabel htmlFor={`${id}-wechat`}>{t("templates.providerTemplate")}</FieldLabel>
        <Input id={`${id}-wechat`} readOnly={!onChange} spellCheck={false} value={wechat.template ?? ""} onChange={(e) => set({ ...wechat, template: e.target.value })} />
      </Field>
      <div className="flex flex-col gap-2">
        <span className="text-sm font-medium">{t("templates.keywords")}</span>
        {params.map(([k, v], i) => (
          <div key={i} className="flex items-center gap-2">
            <Input aria-label={t("templates.keyword")} readOnly={!onChange} spellCheck={false} className="font-mono text-[13px]!" placeholder="thing1" value={k} onChange={(e) => !params.some(([x], j) => j !== i && x === e.target.value) && setParams(params.map((p, j) => (j === i ? [e.target.value, v] : p)))} />
            <Input aria-label={t("templates.keywordData")} readOnly={!onChange} spellCheck={false} className="font-mono text-[13px]!" placeholder={t("templates.keywordData")} value={v} onChange={(e) => setParams(params.map((p, j) => (j === i ? [k, e.target.value] : p)))} />
            {onChange && (
              <Button size="icon-sm" variant="ghost" aria-label={`${t("common.remove")} ${k}`} onClick={() => setParams(params.filter((_, j) => j !== i))}>
                <X />
              </Button>
            )}
          </div>
        ))}
        {onChange && (
          <Button size="sm" variant="outline" className="self-start" disabled={params.some(([k]) => !k)} onClick={() => setParams([...params, ["", ""]])}>
            {t("templates.addKeyword")}
          </Button>
        )}
      </div>
      <Field>
        <FieldLabel htmlFor={`${id}-url`}>{t("templates.wechatURL")}</FieldLabel>
        <Input id={`${id}-url`} readOnly={!onChange} spellCheck={false} className="font-mono text-[13px]!" value={wechat.url ?? ""} onChange={(e) => set({ ...wechat, url: e.target.value })} />
        <FieldDescription>{t("templates.wechatURLHint")}</FieldDescription>
      </Field>
    </Group>
  );
}
