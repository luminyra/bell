import { zodResolver } from "@hookform/resolvers/zod";
import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { FormDialog } from "@luminyra/console/form-dialog";
import { FormField } from "@luminyra/console/form-field";
import { columns } from "@luminyra/console/lib/table";
import { SecretDialog } from "@luminyra/console/secret-dialog";
import { Section } from "@luminyra/console/section";
import { Badge } from "@luminyra/console/ui/badge";
import { Button } from "@luminyra/console/ui/button";
import { Input } from "@luminyra/console/ui/input";
import { Switch } from "@luminyra/console/ui/switch";
import { When } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { Plus } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { useSession } from "@/context/session";
import { api, type AppKey, appPath, enc } from "@/lib/api";
import { appKeysQuery } from "@/lib/queries";
import { required } from "@/lib/schemas";

// Keys are those of an app's backends. A new one is shown once.
export function Keys({ app }: { app: string }) {
  const { t } = useTranslation();
  const { me } = useSession();
  const q = useQuery(appKeysQuery(app));
  const [open, setOpen] = useState(false);
  const [made, setMade] = useState<{ name: string; secret: string } | null>(null);
  const [gone, setGone] = useState<AppKey>();
  const form = useForm({ resolver: zodResolver(z.object({ name: required, admin: z.boolean() })), defaultValues: { name: "", admin: false } });
  const col = columns<AppKey>();
  const cols = col.columns([
    col.accessor("name", {
      header: t("appSettings.keyName"),
      cell: ({ row: { original: k } }) => (
        <span className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
          <span className="font-medium break-all">{k.name}</span>
          {k.admin && <Badge variant="outline">{t("appSettings.keyAdmin")}</Badge>}
          <code className="w-full text-xs text-muted-foreground">{k.hint}</code>
        </span>
      ),
    }),
    col.accessor("createTime", {
      header: t("appSettings.createdBy"),
      cell: ({ row: { original: k } }) => (
        <span className="flex flex-col">
          <When value={k.createTime} />
          {k.createdBy === "import" && <span className="text-xs text-muted-foreground">{t("appSettings.imported")}</span>}
        </span>
      ),
    }),
    ...(me.admin
      ? [
          col.display({
            id: "actions",
            header: () => <span className="sr-only">{t("common.actions")}</span>,
            meta: { align: "right" },
            cell: ({ row: { original: k } }) => <Button size="sm" variant="quietDanger" aria-label={`${t("appSettings.revoke")} ${k.name}`} onClick={() => setGone(k)}>{t("appSettings.revoke")}</Button>,
          }),
        ]
      : []),
  ]);
  return (
    <Section
      flush
      title={t("appSettings.keys")}
      description={t("appSettings.keysHint")}
      action={
        me.admin && (
          <FormDialog
            form={form}
            trigger={<Button size="sm" variant="outline"><Plus />{t("appSettings.newKey")}</Button>}
            open={open}
            onOpenChange={(next) => { if (next) form.reset(); setOpen(next); }}
            title={t("appSettings.newKey")}
            submitLabel={t("common.create")}
            done={null}
            onSubmit={async (v) => {
              const got = await api.post<{ secret: string }>(appPath(app, "/keys"), v);
              setMade({ name: v.name, secret: got.secret });
            }}
          >
            <FormField control={form.control} name="name" label={t("appSettings.keyName")} description={t("appSettings.keyNameHint")}>
              {(field) => <Input {...field} autoComplete="off" spellCheck={false} placeholder="shop-api" />}
            </FormField>
            <FormField control={form.control} name="admin" label={t("appSettings.keyAdmin")} description={t("appSettings.keyAdminHint")}>
              {(field) => <Switch id={field.id} className="w-8!" checked={field.value} onCheckedChange={field.onChange} />}
            </FormField>
          </FormDialog>
        )
      }
    >
      <DataTable error={q.error} columns={cols} rowId={(k) => k.keyId} data={q.data ?? []} loading={q.isPending} empty={t("appSettings.noKeys")} />
      <SecretDialog value={made?.secret ?? null} title={t("appSettings.keyMade", { name: made?.name ?? "" })} description={t("appSettings.keyMadeHint")} onClose={() => setMade(null)} />
      {gone && <ConfirmDialog open onOpenChange={(next) => !next && setGone(undefined)} description={t("appSettings.revokeConfirm", { name: gone.name })} confirmLabel={t("appSettings.revoke")} done={t("appSettings.revoked")} onConfirm={() => api.del(appPath(app, `/keys/${enc(gone.keyId)}`))} />}
    </Section>
  );
}
