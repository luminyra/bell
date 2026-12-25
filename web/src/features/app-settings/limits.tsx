import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { Button } from "@luminyra/console/ui/button";
import { FieldError } from "@luminyra/console/ui/field";
import { Input } from "@luminyra/console/ui/input";
import { Plus, Trash2 } from "lucide-react";
import { useTranslation } from "react-i18next";

import { ChannelIcon, useChannelName } from "@/components/labels";
import { type AppLimit, type Channel, channels } from "@/lib/api";
import { duration, int } from "@/lib/format";

const windows = [60, 600, 3600, 86_400, 604_800];

export const badLimit = (l: AppLimit) => !Number.isInteger(l.limit) || l.limit < 1;

// Limits are how much goes out on a channel at most.
export function Limits({ value, onChange, readOnly }: { value: AppLimit[]; onChange: (v: AppLimit[]) => void; readOnly: boolean }) {
  const { t } = useTranslation();
  const channelName = useChannelName();
  const set = (i: number, change: Partial<AppLimit>) => onChange(value.map((l, k) => (k === i ? { ...l, ...change } : l)));
  return (
    <>
      {value.length === 0 && <p className="text-sm text-muted-foreground">{t("appSettings.noLimits")}</p>}
      <ul className="flex flex-col gap-3 empty:hidden">
        {value.map((l, i) => {
          const spans = [...new Set([...windows, int(l.windowSeconds)])].sort((a, b) => a - b);
          return (
            <li key={i} className="grid grid-cols-2 items-end gap-2 rounded-xl border p-3 sm:grid-cols-[1.2fr_1.2fr_.8fr_1fr_auto]">
              <Labelled text={t("fields.channel")}>
                <SelectDropdown aria-label={t("fields.channel")} disabled={readOnly} value={l.channel} onChange={(c) => set(i, { channel: c as Channel })} items={channels.map((c) => ({ value: c, label: channelName(c), icon: <ChannelIcon channel={c} /> }))} />
              </Labelled>
              <Labelled text={t("appSettings.per")}>
                <SelectDropdown aria-label={t("appSettings.per")} disabled={readOnly} value={l.per} onChange={(per) => set(i, { per })} items={[{ value: "recipient", label: t("appSettings.perRecipient") }, { value: "app", label: t("appSettings.perApp") }]} />
              </Labelled>
              <Labelled text={t("appSettings.most")}>
                <Input aria-label={t("appSettings.most")} inputMode="numeric" disabled={readOnly} aria-invalid={badLimit(l)} value={Number.isNaN(l.limit) ? "" : l.limit} onChange={(e) => set(i, { limit: /^\d+$/.test(e.target.value) ? Number(e.target.value) : NaN })} />
              </Labelled>
              <Labelled text={t("appSettings.within")}>
                <SelectDropdown aria-label={t("appSettings.within")} disabled={readOnly} value={String(int(l.windowSeconds))} onChange={(windowSeconds) => set(i, { windowSeconds })} items={spans.map((s) => ({ value: String(s), label: duration(s) }))} />
              </Labelled>
              {!readOnly && (
                <Button type="button" size="icon" variant="quietDanger" className="max-sm:col-span-2 max-sm:justify-self-end" aria-label={t("appSettings.removeLimit", { n: i + 1 })} onClick={() => onChange(value.filter((_, k) => k !== i))}>
                  <Trash2 />
                </Button>
              )}
              {badLimit(l) && <FieldError className="col-span-full">{t("appSettings.limitBad")}</FieldError>}
            </li>
          );
        })}
      </ul>
      {!readOnly && (
        <Button type="button" size="sm" variant="outline" className="self-start" onClick={() => onChange([...value, { channel: "CHANNEL_SMS", per: "recipient", limit: 5, windowSeconds: "3600" }])}>
          <Plus />
          {t("appSettings.addLimit")}
        </Button>
      )}
    </>
  );
}

function Labelled({ text, children }: { text: string; children: React.ReactNode }) {
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <span className="text-xs text-muted-foreground" aria-hidden="true">{text}</span>
      {children}
    </div>
  );
}
