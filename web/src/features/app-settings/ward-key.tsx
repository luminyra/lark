import { zodResolver } from "@hookform/resolvers/zod";
import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { FormField } from "@luminyra/console/form-field";
import { Row } from "@luminyra/console/section";
import { Button } from "@luminyra/console/ui/button";
import { Input } from "@luminyra/console/ui/input";
import { TriangleAlert } from "lucide-react";
import { useState } from "react";
import { useForm, useWatch } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { FormDialog } from "@/components/form-dialog";
import { Raw } from "@/components/raw";
import { useMaySet } from "@/context/session";
import { useRefuse } from "@/hooks/use-refuse";
import { api, appPath, type AppSettings } from "@/lib/api";
import { required } from "@/lib/schemas";

// WardKey is the key with which lark asks ward where the app's users get their
// notifications. It is written and never read.
export function WardKey({ settings: s, take }: { settings: AppSettings; take: (next: AppSettings) => void }) {
  const { t } = useTranslation();
  const maySet = useMaySet();
  const [open, setOpen] = useState(false);
  const form = useForm({ resolver: zodResolver(z.object({ key: required })), defaultValues: { key: "" } });
  const refuse = useRefuse(form, { key: "key" });
  const readsOnly = useWatch({ control: form.control, name: "key" }).trim().startsWith("rk_");
  const set = async (key: string) => take(await api.post<AppSettings>(appPath(s.app.appId, ":setWardKey"), { key }));
  const label = t(s.wardKeyHint ? "settings.ward.replace" : "settings.ward.set");
  return (
    <Row title={t("settings.ward.title")} description={t("settings.ward.hint")}>
      <div className="flex flex-col gap-3 text-sm">
        <div className="flex min-h-8 flex-wrap items-center gap-2">
          <span className={s.wardKeyHint ? "mr-1" : "mr-1 text-muted-foreground"}>{s.wardKeyHint ? t("settings.saved", { hint: s.wardKeyHint }) : t("settings.ward.none")}</span>
          {/* lark changes nothing else of an app whose rules it cannot read. */}
          {maySet && !s.app.problem && (
            <FormDialog
              form={form}
              trigger={<Button size="sm" variant="outline">{label}</Button>}
              open={open}
              onOpenChange={(next) => { form.reset(); setOpen(next); }}
              title={t(s.wardKeyHint ? "settings.ward.replaceTitle" : "settings.ward.setTitle")}
              description={t("settings.ward.checked")}
              submitLabel={t("common.save")}
              done={t("common.saved")}
              refuse={refuse}
              onSubmit={(v) => set(v.key)}
            >
              <FormField control={form.control} name="key" label={t("settings.ward.key")} description={t(readsOnly ? "settings.ward.readsOnly" : "settings.ward.which")}>
                {(field) => <Input {...field} type="password" autoComplete="new-password" spellCheck={false} placeholder="sk_…" />}
              </FormField>
            </FormDialog>
          )}
          {maySet && !s.app.problem && s.wardKeyHint && <ConfirmDialog trigger={<Button size="sm" variant="ghost">{t("settings.ward.remove")}</Button>} title={t("settings.ward.removeTitle")} description={t("settings.ward.removeConfirm")} confirmLabel={t("settings.ward.remove")} done={t("settings.ward.removed")} onConfirm={() => set("")} />}
        </div>
        {maySet && s.app.problem && <p className="text-pretty text-muted-foreground">{t("settings.ward.repairFirst")}</p>}
        {s.wardKeyProblem && (
          <div className="flex gap-2">
            <TriangleAlert className="mt-0.5 size-4 shrink-0 text-destructive" aria-hidden="true" />
            <div className="min-w-0">
              <p className="text-pretty text-destructive">{t("settings.ward.problem")}</p>
              <Raw className="mt-1">{s.wardKeyProblem}</Raw>
            </div>
          </div>
        )}
      </div>
    </Row>
  );
}
