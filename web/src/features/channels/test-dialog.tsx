import { zodResolver } from "@hookform/resolvers/zod";
import { FormField } from "@luminyra/console/form-field";
import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { Alert, AlertDescription } from "@luminyra/console/ui/alert";
import { Input } from "@luminyra/console/ui/input";
import { Textarea } from "@luminyra/console/ui/textarea";
import { CircleCheck, CircleHelp } from "lucide-react";
import { useRef, useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { FormDialog } from "@/components/form-dialog";
import { useChannelName } from "@/components/labels";
import { api, ApiError, type App, type Channel, channelPath, type TestOutcome } from "@/lib/api";
import { needsTemplate, paramsOf } from "@/lib/channel-form";
import { languageName } from "@/lib/format";
import { required } from "@/lib/schemas";

const person = z.object({ address: required, locale: required, template: z.string().trim(), params: z.string() });

// TestDialog sends one message through a channel's saved settings, to whom the
// operator names. Each test has an ID that bell sends once: it stays while
// nothing changes and no answer came, so that asking again sends nothing twice.
export function TestDialog({ app, channel, providers, groups = [], people = true, dirty, onClose }: { app: App; channel: Channel; providers?: string[]; groups?: string[]; people?: boolean; dirty?: boolean; onClose: () => void }) {
  const { t } = useTranslation();
  const name = useChannelName()(channel);
  const [outcome, setOutcome] = useState<TestOutcome | null>(null);
  const attempt = useRef<{ id: string; of: string } | null>(null);
  const templated = needsTemplate(channel, providers);
  const hook = channel === "CHANNEL_WEBHOOK";
  const schema = person.extend({ address: hook ? z.string() : required, template: templated ? required : z.string().trim() });
  const locales = [...new Set([app.defaultLocale, "zh-CN", "en"])];
  const form = useForm({ resolver: zodResolver(schema), defaultValues: { address: groups.length && !people ? `group:${groups[0]}` : "", locale: app.defaultLocale, template: "", params: "" } });
  const submit = async (v: z.infer<typeof person>) => {
    setOutcome(null);
    const body = { address: hook ? "" : v.address, locale: v.locale, template: templated ? v.template : "", params: templated ? paramsOf(v.params) : [] };
    const of = JSON.stringify(body);
    if (attempt.current?.of !== of) attempt.current = { id: crypto.randomUUID(), of };
    const got = await api.post<TestOutcome>(channelPath(app.appId, channel, ":test"), { requestId: attempt.current.id, ...body });
    if (got.state === "TEST_STATE_FAILED") {
      attempt.current = null;
      throw new ApiError(0, t("channelTest.failed"), "", got.error);
    }
    // An unknown outcome keeps its ID: asking again tells, and sends nothing.
    if (got.state === "TEST_STATE_SENT") attempt.current = null;
    setOutcome(got);
  };
  const note = outcome && (
    <Alert role="status">
      {outcome.state === "TEST_STATE_SENT" ? <CircleCheck className="text-success" /> : <CircleHelp className="text-warning" />}
      <AlertDescription>{outcome.state === "TEST_STATE_SENT" ? (outcome.providerId ? t("test.sentAs", { id: outcome.providerId }) : t("test.sent")) : t("test.unknown")}</AlertDescription>
    </Alert>
  );
  const to = t(channel === "CHANNEL_EMAIL" ? "test.toEmail" : channel === "CHANNEL_SMS" ? "test.toPhone" : channel === "CHANNEL_WECHAT" ? "test.toFollower" : channel === "CHANNEL_PUSH" ? "channelTest.toPush" : channel === "CHANNEL_INBOX" ? "channelTest.toInbox" : "test.toChat");
  return (
    <FormDialog
      form={form}
      open
      onOpenChange={(open) => !open && onClose()}
      title={t("channelTest.title", { channel: name })}
      description={dirty ? `${t("channelTest.hint")} ${t("channelTest.unsaved")}` : t("channelTest.hint")}
      submitLabel={t("test.send")}
      cancelLabel={outcome ? t("common.close") : undefined}
      done={null}
      stay
      note={note}
      onSubmit={submit}
    >
      {hook ? (
        <p className="text-sm text-muted-foreground">{t("channelTest.toWebhook")}</p>
      ) : (
        <FormField control={form.control} name="address" label={t("test.address")} description={to}>
          {(field) => <Input {...field} autoComplete="off" spellCheck={false} placeholder={channel === "CHANNEL_EMAIL" ? "me@example.com" : channel === "CHANNEL_SMS" ? "+8613800138000" : groups.length ? `group:${groups[0]}` : undefined} />}
        </FormField>
      )}
      {templated ? (
        <>
          <FormField control={form.control} name="template" label={t("channelTest.template")} description={t("channelTest.templateHint")}>
            {(field) => <Input {...field} autoComplete="off" spellCheck={false} placeholder={providers?.includes("aliyun") ? "SMS_123456789" : undefined} />}
          </FormField>
          <FormField control={form.control} name="params" label={t("channelTest.params")} description={t("channelTest.paramsHint")}>
            {(field) => <Textarea {...field} rows={3} spellCheck={false} placeholder="code=123456" />}
          </FormField>
        </>
      ) : (
        <FormField control={form.control} name="locale" label={t("fields.locale")}>
          {(field) => <SelectDropdown id={field.id} value={field.value} onChange={field.onChange} items={locales.map((l) => ({ value: l, label: languageName(l) }))} />}
        </FormField>
      )}
    </FormDialog>
  );
}
