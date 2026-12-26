import { SelectDropdown } from "@luminyra/console/select-dropdown";
import { TagInput } from "@luminyra/console/tag-input";
import { useTranslation } from "react-i18next";

import { useKind } from "@/hooks/use-label";
import type { AppRules, AppSettings, GroupAdditions } from "@/lib/api";
import { count, duration } from "@/lib/format";
import { qk } from "@/lib/query-keys";
import { direct, fresh, groups, type Limit, losesCopies, messages, type Mistake, previews, reactions, reports, rulesOf, type Window } from "@/lib/rules";
import { secondsOf } from "@/lib/span";

import { Labelled, LimitField, NumberField, SpanField, Toggle, useMistake } from "./fields";
import { Group, type Question } from "./group";

const additions = ["GROUP_ADDITIONS_MEMBERS", "GROUP_ADDITIONS_ADMINS", "GROUP_ADDITIONS_BACKEND"] as const satisfies GroupAdditions[];

// useReplaces asks before the rules of an app that lark stopped are written
// over: they are all replaced, and nobody knows for how long it kept copies.
export function useReplaces(s: AppSettings) {
  const { t } = useTranslation();
  return (change: Partial<AppRules> = {}): Question | undefined =>
    s.app.stopped ? { title: t("settings.problem.title"), description: t("settings.problem.replace", { time: duration({ ...rulesOf(s), ...change }.reportCopyRetentionSeconds) }), confirmLabel: t("common.save") } : undefined;
}

// Rules are what operators decide for an app, in groups of what belongs
// together. Each group is saved by itself, and the others stay as they are.
export function Rules({ settings: s, save }: { settings: AppSettings; save: (change: Partial<AppRules>) => Promise<unknown> }) {
  const { t } = useTranslation();
  const kind = useKind();
  const replaces = useReplaces(s);
  const rules = rulesOf(s);
  const app = s.app.appId;
  // The word list, which may be long, is not read again for a rule.
  const invalidates = [qk.apps(), qk.appSettings(app), qk.push(app), ["audit"]];
  const yes = (on: boolean) => t(on ? "settings.yes" : "settings.no");
  const limit = (l: Limit) => (l.none ? t("settings.noLimit") : count(Number(l.n)));
  const window = (w: Window) => (w.always ? t("settings.always") : duration(secondsOf(w) ?? 0));
  const [d, g, m, r, x, p] = [direct.read(rules), groups.read(rules), messages.read(rules), reactions.read(rules), reports.read(rules), previews.read(rules)];
  return (
    <>
      <Group
        title={t("settings.direct.title")}
        description={t("settings.direct.hint")}
        value={d}
        facts={[[t("settings.direct.restricted"), yes(d.restricted)], [t("settings.direct.receipts"), yes(d.receipts)]]}
        check={direct.check}
        ask={(v) => replaces(direct.write(v, rules)) ?? (v.restricted && !d.restricted ? { title: t("settings.direct.restrictTitle"), description: t("settings.direct.restrictConfirm"), confirmLabel: t("settings.direct.restrict") } : undefined)}
        save={(v) => save(direct.write(v, rules))}
        invalidates={invalidates}
      >
        {(v, set) => (
          <>
            <Toggle label={t("settings.direct.restricted")} hint={t("settings.direct.restrictedHint")} checked={v.restricted} onChange={(restricted) => set({ restricted })} />
            <Toggle label={t("settings.direct.receipts")} hint={t("settings.direct.receiptsHint")} checked={v.receipts} onChange={(receipts) => set({ receipts })} />
          </>
        )}
      </Group>

      <Group
        title={t("settings.groups.title")}
        description={t("settings.groups.hint")}
        value={g}
        facts={[[t("settings.groups.additions"), t(`settings.groups.who.${g.additions}`)], [t("settings.groups.max"), count(Number(g.max))], [t("settings.groups.created"), limit(g.created)], [t("settings.groups.added"), limit(g.added)], [t("settings.groups.receipts"), yes(g.receipts)]]}
        check={groups.check}
        ask={(v) => replaces(groups.write(v, rules))}
        save={(v) => save(groups.write(v, rules))}
        invalidates={invalidates}
      >
        {(v, set, wrong) => (
          <>
            <LabelledPick label={t("settings.groups.additions")} hint={t(`settings.groups.whoHint.${v.additions}`)} value={v.additions} onChange={(who) => set({ additions: who as GroupAdditions })} items={additions.map((value) => ({ value, label: t(`settings.groups.who.${value}`) }))} />
            <NumberField label={t("settings.groups.max")} hint={t("settings.groups.maxHint")} value={v.max} onChange={(max) => set({ max })} mistake={wrong.max} />
            <LimitField label={t("settings.groups.created")} hint={t("settings.groups.createdHint")} value={v.created} onChange={(created) => set({ created })} mistake={wrong.created} />
            <LimitField label={t("settings.groups.added")} hint={t("settings.groups.addedHint")} value={v.added} onChange={(added) => set({ added })} mistake={wrong.added} />
            <Toggle label={t("settings.groups.receipts")} hint={t("settings.groups.receiptsHint")} checked={v.receipts} onChange={(receipts) => set({ receipts })} />
          </>
        )}
      </Group>

      <Group
        title={t("settings.messages.title")}
        description={t("settings.messages.hint")}
        value={m}
        facts={[[t("settings.messages.recall"), window(m.recall)], [t("settings.messages.edit"), window(m.edit)], [t("settings.messages.moderators"), yes(m.moderators)], [t("settings.messages.mentionAll"), yes(m.mentionAll)], [t("settings.messages.strict"), yes(m.strict)]]}
        check={messages.check}
        ask={(v) => replaces(messages.write(v, rules))}
        save={(v) => save(messages.write(v, rules))}
        invalidates={invalidates}
      >
        {(v, set, wrong) => (
          <>
            <SpanField label={t("settings.messages.recall")} hint={t("settings.messages.recallHint")} value={v.recall} onChange={(recall) => set({ recall })} mistake={wrong.recall} />
            <SpanField label={t("settings.messages.edit")} hint={t("settings.messages.editHint")} value={v.edit} onChange={(edit) => set({ edit })} mistake={wrong.edit} />
            <Toggle label={t("settings.messages.moderators")} hint={t("settings.messages.moderatorsHint")} checked={v.moderators} onChange={(moderators) => set({ moderators })} />
            <Toggle label={t("settings.messages.mentionAll")} hint={t("settings.messages.mentionAllHint")} checked={v.mentionAll} onChange={(mentionAll) => set({ mentionAll })} />
            <Toggle label={t("settings.messages.strict")} hint={t("settings.messages.strictHint")} checked={v.strict} onChange={(strict) => set({ strict })} />
          </>
        )}
      </Group>

      <Group
        title={t("settings.reactions.title")}
        description={t("settings.reactions.hint")}
        value={r}
        facts={[[t("settings.reactions.enabled"), yes(r.enabled)], ...(r.enabled ? [[t("settings.reactions.perUser"), count(Number(r.perUser))], [t("settings.reactions.emojis"), count(Number(r.emojis))]] as [string, string][] : [])]}
        check={reactions.check}
        ask={(v) => replaces(reactions.write(v, rules))}
        save={(v) => save(reactions.write(v, rules))}
        invalidates={invalidates}
      >
        {(v, set, wrong) => (
          <>
            <Toggle label={t("settings.reactions.enabled")} hint={t("settings.reactions.enabledHint")} checked={v.enabled} onChange={(enabled) => set({ enabled })} />
            {v.enabled && <NumberField label={t("settings.reactions.perUser")} value={v.perUser} onChange={(perUser) => set({ perUser })} mistake={wrong.perUser} />}
            {v.enabled && <NumberField label={t("settings.reactions.emojis")} hint={t("settings.reactions.emojisHint")} value={v.emojis} onChange={(emojis) => set({ emojis })} mistake={wrong.emojis} />}
          </>
        )}
      </Group>

      <Group
        title={t("settings.reports.title")}
        description={t("settings.reports.hint")}
        value={x}
        facts={[[t("settings.reports.enabled"), yes(x.enabled)], ...(x.enabled ? [[t("settings.reports.kinds"), x.kinds.map(kind).join(t("common.and"))]] as [string, string][] : []), [t("settings.reports.retention"), duration(secondsOf(x.retention) ?? 0)]]}
        check={reports.check}
        ask={(v) => {
          const change = reports.write(v, rules);
          return replaces(change) ?? (losesCopies(s, change) ? { title: t("settings.reports.shorterTitle"), description: t("settings.reports.shorter", { time: duration(change.reportCopyRetentionSeconds) }), confirmLabel: t("settings.reports.shorterConfirm") } : undefined);
        }}
        save={(v) => save(reports.write(v, rules))}
        invalidates={invalidates}
      >
        {(v, set, wrong) => (
          <>
            <Toggle label={t("settings.reports.enabled")} hint={t("settings.reports.enabledHint")} checked={v.enabled} onChange={(enabled) => set({ enabled })} />
            {(v.enabled || wrong.kinds) && <Kinds value={v.kinds} onChange={(kinds) => set({ kinds })} mistake={wrong.kinds} />}
            <SpanField label={t("settings.reports.retention")} hint={t("settings.reports.retentionHint")} value={v.retention} onChange={(retention) => set({ retention })} mistake={wrong.retention} />
          </>
        )}
      </Group>

      <Group title={t("settings.previews.title")} description={t("settings.previews.hint")} value={p} facts={[[t("settings.previews.hidden"), yes(p.hidden)]]} check={previews.check} ask={(v) => replaces(previews.write(v, rules))} save={(v) => save(previews.write(v, rules))} invalidates={invalidates}>
        {(v, set) => <Toggle label={t("settings.previews.hidden")} hint={t("settings.previews.hiddenHint")} checked={v.hidden} onChange={(hidden) => set({ hidden })} />}
      </Group>
    </>
  );
}

function LabelledPick({ label, hint, ...pick }: { label: string; hint: string; value: string; onChange: (v: string) => void; items: { value: string; label: string }[] }) {
  return <Labelled label={label} hint={hint}>{(control) => <SelectDropdown {...control} {...pick} />}</Labelled>;
}

// Kinds are what someone who reports a message picks from. The app knows each
// by its short name, which the console words where it can.
function Kinds({ value, onChange, mistake }: { value: string[]; onChange: (v: string[]) => void; mistake?: Mistake }) {
  const { t } = useTranslation();
  const wording = useMistake();
  const kind = useKind();
  const worded = (k: string) => (kind(k) === k ? k : <>{kind(k)} <span className="font-mono text-xs text-muted-foreground">{k}</span></>);
  return (
    <Labelled label={t("settings.reports.kinds")} hint={t("settings.reports.kindsHint")} wrong={wording(mistake)}>
      {(control) => <TagInput {...control} value={value} onChange={onChange} show={worded} suggestions={fresh.reportKinds!.map((k) => ({ value: k, label: kind(k) }))} />}
    </Labelled>
  );
}
