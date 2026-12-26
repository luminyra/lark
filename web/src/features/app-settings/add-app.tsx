import { zodResolver } from "@hookform/resolvers/zod";
import { FormField } from "@luminyra/console/form-field";
import { Button } from "@luminyra/console/ui/button";
import { Input } from "@luminyra/console/ui/input";
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { Plus } from "lucide-react";
import { useRef, useState } from "react";
import { useForm } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { z } from "zod";

import { FormDialog } from "@/components/form-dialog";
import { useMaySet } from "@/context/session";
import { useRefuse } from "@/hooks/use-refuse";
import { api, type AppSettings } from "@/lib/api";
import { appsQuery } from "@/lib/queries";
import { required } from "@/lib/schemas";

// AddApp has lark serve another app of ward, appId if it is known, and goes on
// to its settings. Who may not change settings is not offered it. onOpenChange
// hears that the dialog opens, and that it closes with nothing added.
export function AddApp({ appId = "", primary, className, onOpenChange }: { appId?: string; primary?: boolean; className?: string; onOpenChange?: (open: boolean) => void }) {
  const { t } = useTranslation();
  const maySet = useMaySet();
  const navigate = useNavigate();
  const queries = useQueryClient();
  const [open, setOpen] = useState(false);
  const added = useRef(false);
  const form = useForm({ resolver: zodResolver(z.object({ appId: required })), defaultValues: { appId } });
  const refuse = useRefuse(form, { app_id: "appId" });
  if (!maySet) return null;
  return (
    <FormDialog
      form={form}
      trigger={<Button size={primary ? "default" : "sm"} variant={primary ? "default" : "outline"} className={className}><Plus />{t("settings.add.title")}</Button>}
      open={open}
      onOpenChange={(next) => { if (next) { added.current = false; form.reset({ appId }); } setOpen(next); if (!added.current) onOpenChange?.(next); }}
      title={t("settings.add.title")}
      description={t("settings.add.hint")}
      submitLabel={t("settings.add.title")}
      done={t("settings.add.done")}
      refuse={refuse}
      onSubmit={async (v) => {
        const made = await api.post<AppSettings>("apps", v);
        added.current = true;
      // A page of the app is shown only once the app is among those served.
        await queries.fetchQuery({ ...appsQuery, staleTime: 0 });
        void navigate({ to: "/apps/$app/settings", params: { app: made.app.appId } });
      }}
    >
      <FormField control={form.control} name="appId" label={t("settings.id")} description={t("settings.add.idHint")}>
        {(field) => <Input {...field} autoComplete="off" spellCheck={false} className="font-mono" />}
      </FormField>
    </FormDialog>
  );
}
