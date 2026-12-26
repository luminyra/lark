import { zodResolver } from "@hookform/resolvers/zod";
import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { DataTable } from "@luminyra/console/data-table/data-table";
import { FormField } from "@luminyra/console/form-field";
import { columns } from "@luminyra/console/lib/table";
import { SecretDialog } from "@luminyra/console/secret-dialog";
import { Section } from "@luminyra/console/section";
import { Button } from "@luminyra/console/ui/button";
import { Input } from "@luminyra/console/ui/input";
import { When } from "@luminyra/console/when";
import { useQuery } from "@tanstack/react-query";
import { Plus } from "lucide-react";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { FormDialog } from "@/components/form-dialog";
import { OperatorName } from "@/components/operator-name";
import { useMaySet } from "@/context/session";
import { useDialog } from "@/hooks/use-dialog";
import { useRefuse } from "@/hooks/use-refuse";
import { api, type AppKey, appPath, enc } from "@/lib/api";
import { appKeysQuery } from "@/lib/queries";
import { name } from "@/lib/schemas";

// Keys are those of an app's backends. A new one is shown once.
export function Keys({ app }: { app: string }) {
  const { t } = useTranslation();
  const maySet = useMaySet();
  const q = useQuery(appKeysQuery(app));
  const [open, setOpen] = useState(false);
  const [made, setMade] = useState<{ name: string; secret: string } | null>(null);
  const gone = useDialog<AppKey>();
  const form = useForm({ resolver: zodResolver(z.object({ name })), defaultValues: { name: "" } });
  const refuse = useRefuse(form, { name: "name" });
  const col = columns<AppKey>();
  const cols = col.columns([
    col.accessor("name", {
      header: t("common.name"),
      cell: ({ row: { original: k } }) => (
        <span className="flex min-w-0 flex-col">
          <span className="font-medium break-all">{k.name}</span>
          <code className="text-xs text-muted-foreground">{k.hint}</code>
        </span>
      ),
    }),
    col.accessor("createTime", {
      header: t("common.created"),
      cell: ({ row: { original: k } }) => (
        <span className="flex flex-col">
          <When value={k.createTime} />
          <span className="text-xs text-muted-foreground">{k.createdBy === "import" ? t("settings.keys.imported") : <OperatorName id={k.createdBy} />}</span>
        </span>
      ),
    }),
    ...(maySet
      ? [
          col.display({
            id: "actions",
            header: () => <span className="sr-only">{t("common.actions")}</span>,
            meta: { align: "right" },
            cell: ({ row: { original: k } }) => <Button size="sm" variant="quietDanger" aria-label={t("settings.keys.revokeOf", { name: k.name })} onClick={() => gone.show(k)}>{t("settings.keys.revoke")}</Button>,
          }),
        ]
      : []),
  ]);
  return (
    <Section
      flush
      title={t("settings.keys.title")}
      description={t("settings.keys.hint")}
      action={
        maySet && (
          <FormDialog
            form={form}
            trigger={<Button size="sm" variant="outline"><Plus />{t("settings.keys.add")}</Button>}
            open={open}
            onOpenChange={(next) => { if (next) form.reset(); setOpen(next); }}
            title={t("settings.keys.add")}
            description={t("settings.keys.power")}
            submitLabel={t("common.create")}
            done={null}
            refuse={refuse}
            onSubmit={async (v) => {
              const { secret } = await api.post<{ secret: string }>(appPath(app, "/keys"), v);
              setMade({ name: v.name, secret });
            }}
          >
            <FormField control={form.control} name="name" label={t("common.name")} description={t("settings.keys.nameHint")}>
              {(field) => <Input {...field} autoComplete="off" spellCheck={false} placeholder="shop-api" />}
            </FormField>
          </FormDialog>
        )
      }
    >
      <DataTable error={q.error} columns={cols} rowId={(k) => k.keyId} data={q.data ?? []} loading={q.isPending} empty={t("settings.keys.none")} />
      <SecretDialog value={made?.secret ?? null} title={t("settings.keys.made", { name: made?.name ?? "" })} description={t("settings.keys.madeHint")} onClose={() => setMade(null)} />
      {gone.what && <ConfirmDialog open={gone.open} onOpenChange={gone.onOpenChange} title={t("settings.keys.revokeTitle", { name: gone.what.name })} description={t("settings.keys.revokeConfirm")} confirmLabel={t("settings.keys.revoke")} done={t("settings.keys.revoked")} onConfirm={() => api.del(appPath(app, `/keys/${enc(gone.what!.keyId)}`))} />}
    </Section>
  );
}
