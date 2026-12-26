import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { Facts } from "@luminyra/console/facts";
import { useAction } from "@luminyra/console/lib/use-action";
import { Row } from "@luminyra/console/section";
import { Button } from "@luminyra/console/ui/button";
import { FieldGroup } from "@luminyra/console/ui/field";
import { Spinner } from "@luminyra/console/ui/spinner";
import type { QueryKey } from "@tanstack/react-query";
import { type ReactNode, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

import { useUnsaved } from "@/context/open-settings";
import { useMaySet } from "@/context/session";

export interface Question {
  title?: string;
  description: string;
  confirmLabel: string;
}

const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

// Group is a row of settings that are saved together. value is what lark has;
// what is changed of it stays here until it is saved or discarded, whatever is
// saved elsewhere on the page. ask has the operator confirm what may hurt. Who
// may not change settings reads them as facts.
export function Group<D extends object, W extends object>({ title, description, value, facts, check, ask, save, invalidates, children }: {
  title: string;
  description: string;
  value: D;
  facts: [string, ReactNode][];
  check: (d: D) => W;
  ask?: (d: D) => Question | undefined;
  save: (d: D) => Promise<unknown>;
  invalidates: QueryKey[];
  children: (d: D, set: (change: Partial<D>) => void, wrong: Partial<W>) => ReactNode;
}) {
  const { t } = useTranslation();
  const maySet = useMaySet();
  const box = useRef<HTMLFormElement>(null);
  const [draft, setDraft] = useState<D | null>(null);
  const [tried, setTried] = useState(false);
  const [asked, setAsked] = useState<Question | null>(null);
  const now = draft ?? value;
  const dirty = draft !== null && !same(draft, value);
  useUnsaved(title, dirty);
  const clear = () => {
    setDraft(null);
    setTried(false);
  };
  const saving = useAction({
    mutationFn: () => save(now),
    meta: { inline: true, invalidates },
    onSuccess: () => {
      clear();
      toast.success(t("common.saved"));
    },
  });
  const wrong = check(now);
  const submit = () => {
    setTried(true);
    if (Object.keys(wrong).length) return void requestAnimationFrame(() => box.current?.querySelector<HTMLElement>("[aria-invalid=true]")?.focus());
    const question = ask?.(now);
    if (question) setAsked(question);
    else saving.mutate();
  };
  return (
    <Row title={title} description={description}>
      {maySet ? (
        <form ref={box} noValidate className="flex flex-col gap-5" onSubmit={(e) => { e.preventDefault(); submit(); }}>
          <FieldGroup className="gap-5">{children(now, (change) => setDraft({ ...now, ...change }), tried ? wrong : {})}</FieldGroup>
          <ErrorAlert error={saving.error} />
          {dirty && (
            <div className="flex items-center gap-2">
              <Button type="submit" disabled={saving.isPending}>
                {saving.isPending && <Spinner />}
                {t("common.save")}
              </Button>
              <Button type="button" variant="ghost" disabled={saving.isPending} onClick={() => { clear(); saving.reset(); }}>{t("common.discard")}</Button>
            </div>
          )}
        </form>
      ) : (
        <Facts align="end" items={facts} />
      )}
      {asked && <ConfirmDialog open onOpenChange={(open) => !open && setAsked(null)} {...asked} done={t("common.saved")} onConfirm={() => save(now)} onDone={clear} />}
    </Row>
  );
}
