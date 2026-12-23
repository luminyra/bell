import { ErrorAlert } from "@luminyra/console/error-alert";
import { Section } from "@luminyra/console/section";
import { Segmented } from "@luminyra/console/segmented";
import { Field, FieldLabel } from "@luminyra/console/ui/field";
import { Input } from "@luminyra/console/ui/input";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { cn } from "cn";
import { useId, useState } from "react";
import { useTranslation } from "react-i18next";

import { ChannelName } from "@/components/labels";
import { Problems } from "@/features/templates/problems";
import { useDebounced } from "@/hooks/use-debounced";
import { api, ApiError, type Channel, type ChannelPreview, type Preview, type TemplateContent, templatePath } from "@/lib/api";
import { languageName } from "@/lib/format";
import { qk } from "@/lib/query-keys";

// PreviewPane shows what a content would send on a channel, worded by bell
// itself with sample data, as it is typed and before it is saved. It says
// what keeps the content from being published unless the page does (known).
export function PreviewPane({ app, name, content, locale, channel, data, onData, known, className }: { app: string; name: string; content: TemplateContent; locale: string; channel?: Channel; data: Record<string, string>; onData: (d: Record<string, string>) => void; known?: string[]; className?: string }) {
  const { t } = useTranslation();
  const body = { content, locale, data: useDebounced(data) };
  const q = useQuery({
    queryKey: qk.preview(app, name, body),
    queryFn: () => api.post<Preview>(templatePath(app, name, ":preview"), body),
    placeholderData: keepPreviousData,
    staleTime: Infinity,
    gcTime: 60_000,
    enabled: !!channel,
  });
  const shown = q.data?.channels?.find((c) => c.channel === channel);
  const problems = q.data?.problems ?? [];
  return (
    <div className={cn("flex min-w-0 flex-col gap-5", className)}>
      <Section title={t("preview.title")} description={q.data?.locale && q.data.locale !== locale ? t("preview.otherLocale", { name: languageName(q.data.locale) }) : t("preview.hint")}>
        <ErrorAlert error={q.error} />
        {channel && !q.data && !q.error && <Skeleton className="h-40 rounded-xl" />}
        {shown && <Shown key={shown.channel} preview={shown} />}
        {q.data && channel && !shown && <p className="text-sm text-muted-foreground">{t(problems.length > 0 ? "preview.broken" : "preview.nothing")}</p>}
      </Section>
      <Section title={t("preview.data")} description={t("preview.dataHint")}>
        {Object.keys(data).length === 0 ? <p className="text-sm text-muted-foreground">{t("preview.noData")}</p> : <DataFields data={data} onChange={onData} />}
      </Section>
      {problems.some((p) => !known?.includes(p)) && <Problems title={t("preview.problems")} items={problems} />}
    </div>
  );
}

// DataFields edits the sample value of each placeholder.
export function DataFields({ data, onChange }: { data: Record<string, string>; onChange: (d: Record<string, string>) => void }) {
  const id = useId();
  return (
    <div className="grid gap-4 sm:grid-cols-2">
      {Object.entries(data).map(([k, v]) => (
        <Field key={k}>
          <FieldLabel htmlFor={`${id}-${k}`} className="font-mono text-[13px] break-all">{k}</FieldLabel>
          <Input id={`${id}-${k}`} autoComplete="off" value={v} onChange={(e) => onChange({ [k]: e.target.value })} />
        </Field>
      ))}
    </div>
  );
}

// What the frame leaves out of an email: images from elsewhere, and style
// sheets, which the console's Content-Security-Policy forbids.
const foreign = /<(style|link)\b|<img\b[^>]*\bsrc\s*=\s*["']?\s*(https?:|\/\/)/i;

function Shown({ preview: p }: { preview: ChannelPreview }) {
  const { t } = useTranslation();
  const [view, setView] = useState<"html" | "text">("html");
  const params = Object.entries(p.providerParams ?? {});
  return (
    <div className="flex min-w-0 flex-col gap-3 rounded-xl border bg-muted/40 p-4 text-sm">
      <div className="flex flex-wrap items-center justify-between gap-2 text-muted-foreground">
        <ChannelName channel={p.channel} />
        {p.html && <Segmented className="h-8 [&_button]:h-6 [&_button]:px-2 [&_button]:text-xs" label={t("preview.part")} value={view} onChange={setView} items={[{ value: "html", label: "HTML" }, { value: "text", label: t("parts.text") }]} />}
      </div>
      {p.error && <ErrorAlert error={new ApiError(0, t("preview.failed"), "", p.error)} />}
      {(p.subject || p.title) && <p className="font-medium break-words">{p.subject || p.title}</p>}
      {p.body && <p className="break-words whitespace-pre-wrap">{p.body}</p>}
      {/* The frame may run nothing and reach nothing: no script, no form,
          no navigation of the console, and the console's own policy keeps
          it from loading images. */}
      {p.html && view === "html" ? (
        <>
          <iframe title={t("preview.frame")} sandbox="" srcDoc={p.html} className="h-80 w-full rounded-lg border bg-white [color-scheme:light]" />
          {foreign.test(p.html) && <p className="text-xs text-muted-foreground">{t("preview.foreign")}</p>}
        </>
      ) : (
        p.text && <p className={cn("break-words whitespace-pre-wrap", p.channel !== "CHANNEL_EMAIL" && "w-fit max-w-full rounded-2xl rounded-tl-sm bg-card px-4 py-2.5 shadow-soft ring-1 ring-border")}>{p.text}</p>
      )}
      {(p.providerTemplate || params.length > 0) && (
        <dl className="flex flex-col gap-1.5 border-t pt-3 text-xs">
          {p.providerTemplate && <Pair label={t("templates.providerTemplate")} value={p.providerTemplate} />}
          {params.map(([k, v]) => (
            <Pair key={k} label={k} value={v} />
          ))}
        </dl>
      )}
    </div>
  );
}

function Pair({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex justify-between gap-4">
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="min-w-0 font-mono break-all">{value}</dd>
    </div>
  );
}
