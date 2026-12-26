import { ConfirmDialog } from "@luminyra/console/confirm-dialog";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { useAction } from "@luminyra/console/lib/use-action";
import { PageHeader } from "@luminyra/console/page-header";
import { Section } from "@luminyra/console/section";
import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { Button } from "@luminyra/console/ui/button";
import { Input } from "@luminyra/console/ui/input";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { Spinner } from "@luminyra/console/ui/spinner";
import { Textarea } from "@luminyra/console/ui/textarea";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi } from "@tanstack/react-router";
import { useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

import { useUnsaved } from "@/context/open-settings";
import { useMaySet } from "@/context/session";
import { useDebounced } from "@/hooks/use-debounced";
import { useShown } from "@/hooks/use-shown";
import { api, ApiError, appPath, type WordList, type WordListMode } from "@/lib/api";
import { bytes, count } from "@/lib/format";
import { wordListQuery } from "@/lib/queries";
import { qk } from "@/lib/query-keys";
import { refusalOf } from "@/lib/refusal";
import { faultOf, lineAt, most, readWords, type Words } from "@/lib/words";

import { Labelled } from "./fields";
import { FileButton } from "./file-button";
import { Frame } from "./frame";
import { Notice } from "./notice";

const page = getRouteApi("/apps/$app/settings/words");

const modes = ["WORD_LIST_MODE_OFF", "WORD_LIST_MODE_MASK", "WORD_LIST_MODE_REJECT"] as const satisfies WordListMode[];

// WordListPage is the words that the texts of an app are checked against.
export function WordListPage() {
  const { t } = useTranslation();
  const { app } = page.useParams();
  const q = useQuery(wordListQuery(app));
  return (
    <>
      <PageHeader title={t("settings.words.title")} description={t("settings.words.hint")} />
      <ErrorAlert error={q.error} className="mb-5" />
      {q.isPending && <Skeleton className="h-96 rounded-xl" role="status" aria-label={t("common.loading")} />}
      {q.data && <Shown key={app} app={app} latest={q.data} />}
    </>
  );
}

function Shown({ app, latest }: { app: string; latest: WordList }) {
  const { t } = useTranslation();
  const { shown: list, round, unsaved, open, take } = useShown(latest, wordListQuery(app));
  return (
    <Frame open={open} unsaved={unsaved} round={round}>
      {list.problem && <Notice title={t("settings.words.problem")} problem={list.problem}>{t("settings.words.problemHint")}</Notice>}
      <Editor list={list} save={async (mode, words) => take(await api.put<WordList>(appPath(app, "/wordList"), { revision: list.revision ?? "0", mode, words }))} app={app} />
    </Frame>
  );
}

const lineHeight = 20;

// Editor holds the list as text, up to 1 MiB of it. The browser keeps what is
// typed, and React only hears of it: a field that React fills anew at each key
// is too slow at that size, as is reading the words before the typing pauses.
function Editor({ app, list, save }: { app: string; list: WordList; save: (mode: WordListMode, words: string) => Promise<unknown> }) {
  const { t } = useTranslation();
  const maySet = useMaySet();
  const box = useRef<HTMLTextAreaElement>(null);
  const saved = list.words ?? "";
  const known = modes.find((m) => m === list.mode);
  const [picked, setPicked] = useState<WordListMode | null>(null);
  const [text, setText] = useState(saved);
  const [base, setBase] = useState(saved);
  const [tried, setTried] = useState(false);
  const [emptying, setEmptying] = useState(false);
  if (base !== saved) {
    // What lark has is new. It is shown, unless something else is typed here.
    setBase(saved);
    if (text === base) setText(saved);
  }
  const mode = picked ?? known ?? "WORD_LIST_MODE_OFF";
  const dirty = (picked !== null && picked !== known) || text !== saved;
  // A mode that lark does not know, as after a change by hand, is set anew.
  const savable = dirty || (!known && Number(list.revision ?? 0) > 0);
  useUnsaved("words", dirty);
  const settled = useDebounced(text);
  const read = useMemo(() => readWords(settled), [settled]);
  const before = useMemo(() => readWords(saved).words, [saved]);
  const saving = useAction({
    mutationFn: () => save(mode, text),
    meta: { inline: true, invalidates: [qk.wordList(app), ["audit"]] },
    onSuccess: () => {
      setPicked(null);
      setTried(false);
      toast.success(t("common.saved"));
    },
  });

  // What is wrong: what can be read off the text, and then what lark said.
  const refused = saving.error instanceof ApiError ? saving.error : null;
  const wrong = read.wrong ?? (refused ? faultOf(refused.detail, text) : undefined);
  const lacking = (r: Words) => (r.bytes > most ? t("settings.words.tooLong", { size: bytes(r.bytes) }) : tried && mode !== "WORD_LIST_MODE_OFF" && !r.words && !r.wrong ? t("settings.refusals.noWords") : "");
  const refusal = refusalOf(refused);
  const said = wrong ? t(`settings.words.faults.${wrong.fault}`, { line: count(wrong.line) }) : lacking(read) || (refusal && refusal.key !== "other" ? t(`settings.refusals.${refusal.key}` as "settings.refusals.other") : "");

  const type = (next: string) => {
    setText(next);
    if (saving.error) saving.reset();
  };
  const put = (next: string) => {
    if (box.current) box.current.value = next;
    type(next);
  };
  const goTo = (line: number) => {
    const area = box.current;
    if (!area) return;
    const [start, end] = lineAt(area.value, line);
    area.focus();
    area.setSelectionRange(start, end);
    area.scrollTop = Math.max(0, (line - 1) * lineHeight - area.clientHeight / 2);
    area.scrollLeft = 0;
  };
  const submit = () => {
    setTried(true);
    const now = readWords(text);
    if (now.wrong) return goTo(now.wrong.line);
    if (now.bytes > most || (mode !== "WORD_LIST_MODE_OFF" && !now.words)) return box.current?.focus();
    if (before && !now.words) setEmptying(true);
    else saving.mutate();
  };
  const size = t("settings.words.size", { size: bytes(read.bytes), most: bytes(most) });
  return (
    <Section title={t("settings.words.list")} description={t("settings.words.when")}>
      <form noValidate className="flex flex-col gap-5" onSubmit={(e) => { e.preventDefault(); submit(); }}>
        <Labelled label={t("settings.words.mode")} hint={t(`settings.words.modeHint.${mode}`)}>
          {(control) => !maySet ? <Input {...control} className="sm:w-80!" readOnly value={t(`settings.words.modes.${mode}`)} /> : <SelectDropdown {...control} className="sm:w-80" value={mode} onChange={(v) => { setPicked(v as WordListMode); if (saving.error) saving.reset(); }} items={modes.map((value) => ({ value, label: t(`settings.words.modes.${value}`) }))} />}
        </Labelled>
        <Labelled label={t("settings.words.words")} hint={t("settings.words.format")} wrong={said}>
          {(control) => (
            <>
              <Filled {...control} box={box} value={text} readOnly={!maySet} onType={type} />
              <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
                <p className="text-sm text-muted-foreground tabular-nums" role="status">
                  {t("settings.words.count", { count: read.words, number: count(read.words) })}
                  {read.exceptions > 0 && `${t("common.and")}${t("settings.words.exceptions", { count: read.exceptions, number: count(read.exceptions) })}`}
                  {` · ${size}`}
                </p>
                <span className="flex flex-wrap gap-2 empty:hidden">
                  {wrong && <Button type="button" size="sm" variant="outline" onClick={() => goTo(wrong.line)}>{t("settings.words.goTo", { line: count(wrong.line) })}</Button>}
                  {maySet && <FileButton accept=".txt,text/plain" most={most} label={t("settings.words.file")} onText={put} />}
                </span>
              </div>
            </>
          )}
        </Labelled>
        {!said && <ErrorAlert error={saving.error} />}
        {maySet && savable && (
          <div className="flex items-center gap-2">
            <Button type="submit" disabled={saving.isPending}>
              {saving.isPending && <Spinner />}
              {t("common.save")}
            </Button>
            <Button type="button" variant="ghost" disabled={saving.isPending} onClick={() => { put(saved); setPicked(null); setTried(false); saving.reset(); }}>{t("common.discard")}</Button>
          </div>
        )}
      </form>
      <ConfirmDialog
        open={emptying}
        onOpenChange={setEmptying}
        title={t("settings.words.emptyTitle")}
        description={t("settings.words.emptyConfirm", { count: before, number: count(before) })}
        confirmLabel={t("settings.words.empty")}
        done={t("common.saved")}
        onConfirm={() => save(mode, text)}
        onDone={() => { setPicked(null); setTried(false); }}
      />
    </Section>
  );
}

// Filled is the field itself, which the browser fills. value goes in when it
// was not typed there: at first, and when lark has something new.
function Filled({ box, value, readOnly, onType, ...control }: { box: React.RefObject<HTMLTextAreaElement | null>; value: string; readOnly: boolean; onType: (text: string) => void; id: string; "aria-invalid": boolean; "aria-describedby": string | undefined }) {
  const typed = useRef("");
  return (
    <Textarea
      {...control}
      ref={(area) => {
        box.current = area;
        if (area && value !== typed.current) {
          typed.current = value;
          if (area.value !== value) area.value = value;
        }
      }}
      readOnly={readOnly}
      wrap="off"
      spellCheck={false}
      autoComplete="off"
      autoCapitalize="off"
      className="field-sizing-fixed h-96 resize-y overflow-auto font-mono text-[13px]! leading-5!"
      onInput={(e) => {
        typed.current = e.currentTarget.value;
        onType(typed.current);
      }}
    />
  );
}
