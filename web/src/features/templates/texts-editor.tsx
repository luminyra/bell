import { EmptyState } from "@luminyra/console/empty-state";
import { Section } from "@luminyra/console/section";
import { Button } from "@luminyra/console/ui/button";
import { Field, FieldDescription, FieldLabel } from "@luminyra/console/ui/field";
import { Input } from "@luminyra/console/ui/input";
import { Textarea } from "@luminyra/console/ui/textarea";
import { cn } from "cn";
import { Plus, Trash2 } from "lucide-react";
import { useId, useState } from "react";
import { useTranslation } from "react-i18next";

import { ChannelIcon, useChannelName } from "@/components/labels";
import type { App, Channel, TemplateContent } from "@/lib/api";
import { languageName } from "@/lib/format";
import { localesOf, type Part, partsOf, reachable, removeLocale, setText, textOf } from "@/lib/template";

// TextsEditor words a template: a locale, a channel, and its words there.
export function TextsEditor({ app, content, onChange, locale, onLocale, channel, onChannel }: { app: App; content: TemplateContent; onChange?: (c: TemplateContent) => void; locale: string; onLocale: (l: string) => void; channel?: Channel; onChannel: (c: Channel) => void }) {
  const { t } = useTranslation();
  const channelName = useChannelName();
  const known = localesOf(content, app.defaultLocale);
  // A locale just added has no words yet, so the content does not name it.
  const locales = known.includes(locale) ? known : [...known, locale];
  const [adding, setAdding] = useState(false);
  const channels = reachable(content);
  return (
    <Section
      title={t("templates.texts")}
      description={t("templates.textsHint")}
      action={
        onChange && locale !== app.defaultLocale && (
          <Button size="sm" variant="ghost" onClick={() => { onChange(removeLocale(content, locale)); onLocale(app.defaultLocale); }}>
            <Trash2 />
            {t("templates.removeLocale", { name: languageName(locale) })}
          </Button>
        )
      }
    >
      <div className="flex flex-wrap items-center gap-1.5" role="group" aria-label={t("fields.locale")}>
        {locales.map((l) => (
          <Chip key={l} on={l === locale} onClick={() => onLocale(l)} title={l}>
            {languageName(l)}
            {l === app.defaultLocale && <span className="text-xs font-normal">{t("templates.default")}</span>}
          </Chip>
        ))}
        {onChange && !adding && (
          <Button size="sm" variant="ghost" onClick={() => setAdding(true)}>
            <Plus />
            {t("templates.addLocale")}
          </Button>
        )}
        {adding && <AddLocale taken={locales} onAdd={(l) => { onLocale(l); setAdding(false); }} onCancel={() => setAdding(false)} />}
      </div>
      <div className="flex flex-wrap gap-1.5 border-t pt-4" role="group" aria-label={t("fields.channel")}>
        {channels.map((c) => {
          const words = textOf(content, locale, c);
          const empty = partsOf(c).length > 0 && !partsOf(c).some((p) => words[p]);
          return (
            <Chip key={c} on={c === channel} onClick={() => onChannel(c)} title={empty ? t("templates.wordless") : undefined}>
              <ChannelIcon channel={c} className="text-current" />
              {channelName(c)}
              {empty && <span className="size-1.5 rounded-full bg-warning"><span className="sr-only">{t("templates.wordless")}</span></span>}
            </Chip>
          );
        })}
      </div>
      {!channel ? (
        <EmptyState>{t("templates.noChannels")}</EmptyState>
      ) : partsOf(channel).length === 0 ? (
        <p className="text-sm text-muted-foreground">{t("templates.wechatWords")}</p>
      ) : (
        <Words key={`${locale} ${channel}`} content={content} onChange={onChange} locale={locale} channel={channel} standard={app.defaultLocale} />
      )}
    </Section>
  );
}

function Chip({ on, onClick, title, children }: { on: boolean; onClick: () => void; title?: string; children: React.ReactNode }) {
  return (
    <button type="button" aria-pressed={on} title={title} onClick={onClick} className={cn("inline-flex h-8 items-center gap-1.5 rounded-lg border px-3 text-sm font-medium outline-ring transition-colors focus-visible:outline-2", on ? "border-transparent bg-brand-wash text-brand-ink" : "text-muted-foreground hover:bg-muted hover:text-foreground")}>
      {children}
    </button>
  );
}

function AddLocale({ taken, onAdd, onCancel }: { taken: string[]; onAdd: (locale: string) => void; onCancel: () => void }) {
  const { t } = useTranslation();
  const [text, setText] = useState("");
  const add = () => {
    try {
      const [locale] = Intl.getCanonicalLocales(text.trim());
      if (locale) onAdd(taken.includes(locale) ? taken.find((l) => l === locale)! : locale);
    } catch {
      // Not a language tag: keep the field for another try.
    }
  };
  const valid = (() => {
    try {
      return !text.trim() || Intl.getCanonicalLocales(text.trim()).length > 0;
    } catch {
      return false;
    }
  })();
  return (
    <form className="flex items-center gap-1.5" onSubmit={(e) => { e.preventDefault(); add(); }}>
      <Input autoFocus className="h-8 w-28" aria-label={t("templates.localeTag")} aria-invalid={!valid} placeholder="zh-CN" spellCheck={false} value={text} onChange={(e) => setText(e.target.value)} onKeyDown={(e) => e.key === "Escape" && onCancel()} />
      <Button type="submit" size="sm" disabled={!text.trim() || !valid}>
        {t("common.add")}
      </Button>
      <Button size="sm" variant="ghost" onClick={onCancel}>
        {t("common.cancel")}
      </Button>
    </form>
  );
}

const tall: Partial<Record<Part, string>> = { text: "min-h-28", html: "min-h-40 font-mono text-[13px]!", body: "min-h-20" };

function Words({ content, onChange, locale, channel, standard }: { content: TemplateContent; onChange?: (c: TemplateContent) => void; locale: string; channel: Channel; standard: string }) {
  const { t } = useTranslation();
  const id = useId();
  const words = textOf(content, locale, channel);
  // Under a locale's empty field stand the default locale's words, which
  // its readers get instead.
  const original = locale === standard ? undefined : textOf(content, standard, channel);
  return (
    <div className="flex flex-col gap-5">
      {partsOf(channel).map((part) => {
        const props = {
          id: `${id}-${part}`,
          value: words[part] ?? "",
          readOnly: !onChange,
          placeholder: original?.[part] || undefined,
          lang: locale,
          onChange: (e: { target: { value: string } }) => onChange?.(setText(content, { ...words, [part]: e.target.value })),
        };
        return (
          <Field key={part}>
            <FieldLabel htmlFor={props.id}>{t(`parts.${part}`)}</FieldLabel>
            {part in tall ? <Textarea {...props} spellCheck={part !== "html"} className={cn("max-h-[60svh]", tall[part])} /> : <Input {...props} />}
            {part === "html" && <FieldDescription>{t("parts.htmlHint")}</FieldDescription>}
          </Field>
        );
      })}
    </div>
  );
}
