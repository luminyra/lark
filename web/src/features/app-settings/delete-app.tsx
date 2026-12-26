import { zodResolver } from "@hookform/resolvers/zod";
import { FormField } from "@luminyra/console/form-field";
import { Row, Settings } from "@luminyra/console/section";
import { Button } from "@luminyra/console/ui/button";
import { Input } from "@luminyra/console/ui/input";
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { Trash2 } from "lucide-react";
import { useMemo, useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { FormDialog } from "@/components/form-dialog";
import { useApp } from "@/hooks/use-apps";
import { api, type App, appPath } from "@/lib/api";
import { qk } from "@/lib/query-keys";

// DeleteApp ends that lark serves an app, once its ID was typed.
export function DeleteApp({ id }: { id: string }) {
  const { t } = useTranslation();
  const { name } = useApp(id);
  const navigate = useNavigate();
  const queries = useQueryClient();
  const [open, setOpen] = useState(false);
  const schema = useMemo(() => z.object({ id: z.string().trim().refine((v) => v === id, { error: () => t("settings.delete.wrong") }) }), [id, t]);
  const form = useForm({ resolver: zodResolver(schema), defaultValues: { id: "" } });
  return (
    <Settings>
      <Row title={t("settings.delete.title")} description={t("settings.delete.hint")}>
        <FormDialog
          form={form}
          trigger={<Button size="sm" variant="destructive"><Trash2 />{t("settings.delete.title")}</Button>}
          open={open}
          onOpenChange={(next) => { if (next) form.reset(); setOpen(next); }}
          title={t("settings.delete.confirmTitle", { name })}
          description={t("settings.delete.confirm")}
          submitLabel={t("settings.delete.title")}
          destructive
          done={t("settings.delete.done")}
          onSubmit={async () => {
            await api.del(appPath(id));
            // The first page leads to an app that is still there.
            queries.setQueryData<App[]>(qk.apps(), (apps) => apps?.filter((a) => a.appId !== id));
            await navigate({ to: "/", ignoreBlocker: true });
          }}
        >
          <FormField control={form.control} name="id" label={t("settings.delete.type")} description={<code className="break-all">{id}</code>}>
            {(field) => <Input {...field} autoComplete="off" spellCheck={false} className="font-mono" />}
          </FormField>
        </FormDialog>
      </Row>
    </Settings>
  );
}
