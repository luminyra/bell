import { zodResolver } from "@hookform/resolvers/zod";
import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { Row } from "@luminyra/console/section";
import { Button } from "@luminyra/console/ui/button";
import { Input } from "@luminyra/console/ui/input";
import { TriangleAlert } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { Raw } from "@/components/raw";
import { useSession } from "@/context/session";
import { api, appPath, type AppSettings } from "@/lib/api";
import { required } from "@/lib/schemas";

// WardKey is the key with which bell asks ward about the app's users. It is
// written and never read.
export function WardKey({ settings: s }: { settings: AppSettings }) {
  const { t } = useTranslation();
  const { me } = useSession();
  const [open, setOpen] = useState(false);
  const form = useForm({ resolver: zodResolver(z.object({ key: required })), defaultValues: { key: "" } });
  const set = (key: string) => api.post(appPath(s.app.appId, ":setWardKey"), { key });
  return (
    <Row title={t("appSettings.wardKey")} description={t(s.app.operators ? "appSettings.wardKeyOperators" : "appSettings.wardKeyHint")}>
      <div className="flex flex-col gap-2 text-sm">
        <div className="flex flex-wrap items-center gap-2">
          <span className={s.wardKeyHint ? "mr-1 font-mono text-[13px]" : "mr-1 text-muted-foreground"}>{s.wardKeyHint ? t("appSettings.wardKeySaved", { hint: s.wardKeyHint }) : t("appSettings.wardKeyNone")}</span>
          {me.admin && (
            <FormDialog
              form={form}
              trigger={<Button size="sm" variant="outline">{t(s.wardKeyHint ? "appSettings.wardKeyReplace" : "appSettings.wardKeySet")}</Button>}
              open={open}
              onOpenChange={(next) => { if (next) form.reset(); setOpen(next); }}
              title={t(s.wardKeyHint ? "appSettings.wardKeyReplace" : "appSettings.wardKeySet")}
              description={t("appSettings.wardKeyChecked")}
              onSubmit={(v) => set(v.key)}
            >
              <FormField control={form.control} name="key" label={t("appSettings.wardKeyLabel")}>
                {(field) => <Input {...field} type="password" autoComplete="new-password" spellCheck={false} placeholder={s.app.operators ? "rk_…" : "rk_… / sk_…"} />}
              </FormField>
            </FormDialog>
          )}
          {me.admin && s.wardKeyHint && <ConfirmDialog trigger={<Button size="sm" variant="ghost">{t("appSettings.wardKeyRemove")}</Button>} description={t("appSettings.wardKeyRemoveConfirm", { name: s.app.name })} confirmLabel={t("appSettings.wardKeyRemove")} onConfirm={() => set("")} />}
        </div>
        {s.wardKeyProblem && (
          <div className="flex gap-2 text-destructive">
            <TriangleAlert className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
            <Raw>{s.wardKeyProblem}</Raw>
          </div>
        )}
      </div>
    </Row>
  );
}
