import { zodResolver } from "@hookform/resolvers/zod";
import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { Input } from "@luminyra/console/ui/input";
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { api, type AppSettings } from "@/lib/api";
import { languageName } from "@/lib/format";
import { appsQuery } from "@/lib/queries";
import { required } from "@/lib/schemas";

import { Language } from "./language";

// AddApp has bell serve another app of ward, appId if it is known, and goes on
// to its channels.
export function AddApp({ appId = "", onClose }: { appId?: string; onClose: () => void }) {
  const { t, i18n } = useTranslation();
  const navigate = useNavigate();
  const queries = useQueryClient();
  const form = useForm({ resolver: zodResolver(z.object({ appId: required, defaultLocale: required })), defaultValues: { appId, defaultLocale: i18n.language.startsWith("zh") ? "zh-CN" : "en" } });
  return (
    <FormDialog
      form={form}
      open
      onOpenChange={(open) => !open && onClose()}
      title={t("appSettings.add")}
      description={t("appSettings.addHint")}
      submitLabel={t("appSettings.add")}
      onSubmit={async (v) => {
        const made = await api.post<AppSettings>("apps", v);
        // The page of the app needs the list that it is in.
        await queries.fetchQuery({ ...appsQuery, staleTime: 0 });
        void navigate({ to: "/apps/$app/channels", params: { app: made.app.appId } });
      }}
    >
      <FormField control={form.control} name="appId" label={t("appSettings.id")} description={t("appSettings.idHint")}>
        {(field) => <Input {...field} autoComplete="off" spellCheck={false} className="font-mono" />}
      </FormField>
      <FormField control={form.control} name="defaultLocale" label={t("appSettings.language")} description={t("appSettings.languageHint")}>
        {(field) => <Language id={field.id} value={field.value} onChange={field.onChange} title={languageName(field.value)} />}
      </FormField>
    </FormDialog>
  );
}
