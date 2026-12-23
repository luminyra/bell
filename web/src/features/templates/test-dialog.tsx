import { zodResolver } from "@hookform/resolvers/zod";
import { FormField } from "@luminyra/console/form-field";
import { useResetOn } from "@luminyra/console/lib/use-reset-on";
import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { Alert, AlertDescription } from "@luminyra/console/ui/alert";
import { Input } from "@luminyra/console/ui/input";
import { CircleCheck, CircleHelp } from "lucide-react";
import { useRef, useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { FormDialog } from "@/components/form-dialog";
import { useChannelName } from "@/components/labels";
import { DataFields } from "@/features/templates/preview-pane";
import { api, ApiError, type App, type Channel, type Template, templatePath, type TestOutcome } from "@/lib/api";
import { languageName } from "@/lib/format";
import { required } from "@/lib/schemas";
import { localesOf } from "@/lib/template";

const schema = z.object({ source: z.enum(["draft", "live"]), channel: required, address: required, locale: required });

// TestDialog sends the saved draft, or the live version, to one address
// that the operator enters. A test carries an ID, and bell sends each ID
// once: the ID stays while nothing changes and no answer came, so that
// trying again after a lost answer sends nothing twice.
export function TestDialog({ app, template, live, dirty, channels, channel, locale, data: sample, open, onOpenChange }: { app: App; template: Template; live: number; dirty: boolean; channels: Channel[]; channel?: Channel; locale: string; data: Record<string, string>; open: boolean; onOpenChange: (open: boolean) => void }) {
  const { t } = useTranslation();
  const channelName = useChannelName();
  const [data, setData] = useState(sample);
  const [outcome, setOutcome] = useState<TestOutcome | null>(null);
  const attempt = useRef<{ id: string; of: string } | null>(null);
  const locales = localesOf(template.content ?? {}, app.defaultLocale);
  const values = { source: "draft" as const, channel: channel && channels.includes(channel) ? channel : (channels[0] ?? ""), address: "", locale: locales.includes(locale) ? locale : app.defaultLocale };
  const form = useForm({ resolver: zodResolver(schema), defaultValues: values });
  useResetOn(open, (open) => {
    if (!open) return;
    form.reset(values);
    setData(sample);
    setOutcome(null);
    attempt.current = null;
  });
  const picked = form.watch("channel") as Channel;
  const submit = async (v: z.infer<typeof schema>) => {
    setOutcome(null);
    const body = { version: v.source === "live" ? live : 0, revision: v.source === "live" ? "0" : template.revision, channel: v.channel, address: v.address, locale: v.locale, data };
    const of = JSON.stringify(body);
    if (attempt.current?.of !== of) attempt.current = { id: crypto.randomUUID(), of };
    const got = await api.post<TestOutcome>(templatePath(app.appId, template.name, ":sendTest"), { requestId: attempt.current.id, ...body });
    if (got.state === "TEST_STATE_FAILED") {
      attempt.current = null;
      throw new ApiError(0, t("test.failed"), "", got.error);
    }
    // An unknown outcome keeps its ID: asking again tells, and sends nothing.
    if (got.state === "TEST_STATE_SENT") attempt.current = null;
    setOutcome(got);
  };
  const note = outcome && (
    <Alert role="status">
      {outcome.state === "TEST_STATE_SENT" ? <CircleCheck className="text-success" /> : <CircleHelp className="text-warning" />}
      <AlertDescription>{outcome.state === "TEST_STATE_SENT" ? outcome.providerId ? t("test.sentAs", { id: outcome.providerId }) : t("test.sent") : t("test.unknown")}</AlertDescription>
    </Alert>
  );
  return (
    <FormDialog form={form} open={open} onOpenChange={(next) => next || onOpenChange(false)} title={t("templates.test")} description={t("test.hint")} submitLabel={t("test.send")} cancelLabel={outcome ? t("common.close") : undefined} done={null} stay note={note} onSubmit={submit}>
      {live > 0 && (
        <FormField control={form.control} name="source" label={t("test.what")} description={dirty ? t("test.unsaved") : undefined}>
          {(field) => <SelectDropdown id={field.id} value={field.value} onChange={field.onChange} items={[{ value: "draft", label: t("test.draft") }, { value: "live", label: t("templates.live", { version: live }) }]} />}
        </FormField>
      )}
      <div className="grid gap-5 sm:grid-cols-2">
        <FormField control={form.control} name="channel" label={t("fields.channel")}>
          {(field) => <SelectDropdown id={field.id} value={field.value} onChange={field.onChange} items={channels.map((c) => ({ value: c, label: channelName(c) }))} />}
        </FormField>
        <FormField control={form.control} name="locale" label={t("fields.locale")}>
          {(field) => <SelectDropdown id={field.id} value={field.value} onChange={field.onChange} items={locales.map((l) => ({ value: l, label: languageName(l) }))} />}
        </FormField>
      </div>
      <FormField control={form.control} name="address" label={t("test.address")} description={t(picked === "CHANNEL_EMAIL" ? "test.toEmail" : picked === "CHANNEL_SMS" ? "test.toPhone" : picked === "CHANNEL_WECHAT" ? "test.toFollower" : "test.toChat")}>
        {(field) => <Input {...field} autoComplete="off" spellCheck={false} placeholder={picked === "CHANNEL_EMAIL" ? "me@example.com" : picked === "CHANNEL_SMS" ? "+8613800138000" : undefined} />}
      </FormField>
      {Object.keys(data).length > 0 && <DataFields data={data} onChange={(d) => setData({ ...data, ...d })} />}
    </FormDialog>
  );
}
