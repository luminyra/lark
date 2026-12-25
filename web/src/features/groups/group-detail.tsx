import { DetailHeader } from "@luminyra/console/detail-header";
import { Copyable, Facts } from "@luminyra/console/facts";
import { moreLink, overviewColumns, Todos } from "@luminyra/console/overview";
import { Section } from "@luminyra/console/section";
import { Button } from "@luminyra/console/ui/button";
import { useQuery } from "@tanstack/react-query";
import { getRouteApi, Link, useNavigate } from "@tanstack/react-router";
import { FolderX, Mic, MicOff, ScrollText, Trash2, Users } from "lucide-react";
import { useTranslation } from "react-i18next";

import { ReasonDialog } from "@/components/acts";
import { Detail } from "@/components/detail";
import { Privacy } from "@/components/notes";
import { PersonName } from "@/components/person";
import { WaitingReport } from "@/components/report-parts";
import { GroupPill } from "@/components/state";
import { Trail } from "@/components/trail";
import { useMayChange } from "@/context/session";
import { useDialog } from "@/hooks/use-dialog";
import { api, type Group, type GroupDetail, groupPath } from "@/lib/api";
import { atLeast, count, int, moment } from "@/lib/format";
import { groupQuery, queueQuery } from "@/lib/queries";

import { Members } from "./members";

const route = getRouteApi("/apps/$app/groups/$group");

export function GroupPage() {
  const { app, group } = route.useParams();
  const q = useQuery(groupQuery(app, group));
  return (
    <Detail query={q} title={group}>
      {(d) => <Page key={d.group.conversationId} detail={d} />}
    </Detail>
  );
}

// Page is one group: its settings, its members, the reports that wait and, for
// an admin, what can be done about it.
function Page({ detail: d }: { detail: GroupDetail }) {
  const { t } = useTranslation();
  const mayChange = useMayChange();
  const g = d.group;
  const queue = useQuery(queueQuery(g.appId, { conversationId: g.conversationId }));
  const all = g.state === "GROUP_STATE_SILENCED";
  return (
    <>
      <DetailHeader
        name={g.name || t("groups.unnamed")}
        icon={Users}
        status={<GroupPill state={g.state} />}
        actions={mayChange && <><SilenceAll group={g} /><Disband group={g} /></>}
        label={t("groups.facts")}
        facts={[
          [t("groups.owner"), <PersonName key="owner" app={g.appId} person={g.owner} />],
          [t("groups.members"), count(g.memberCount)],
          [t("groups.messages"), count(int(g.messageCount))],
          [t("groups.created"), moment(g.createTime)],
          [t("groups.active"), moment(g.updateTime)],
          [t("groups.id"), <Copyable key="id" value={g.conversationId} />],
        ]}
      />
      <div className={overviewColumns}>
        <div>
          <Todos
            title={t("overview.waiting")}
            count={queue.data?.length ?? 0}
            done={t("groups.noReports")}
            loading={queue.isPending}
            error={queue.error}
            action={<Link to="/apps/$app/reports" params={{ app: g.appId }} search={{ state: "all", group: g.conversationId }} className={moreLink}>{t("groups.allReports")}</Link>}
          >
            {queue.data?.map((r) => <WaitingReport key={r.reportId} report={r} here />)}
          </Todos>
          <Members group={g} />
        </div>
        <div>
          <Section title={t("groups.settings")}>
            <Facts
              align="end"
              items={[
                [t("groups.speaking"), t(all ? "groups.adminsSpeak" : "groups.everyoneSpeaks")],
                [t("groups.silencedNow"), count(d.silencedCount ?? 0)],
                [t("overview.open"), atLeast(d.openReports)],
                !!d.avatarKey && [t("groups.picture"), <Copyable key="picture" value={d.avatarKey} />],
                ...Object.entries(d.attributes ?? {}).map(([k, v]): [React.ReactNode, React.ReactNode] => [<span key="k" className="font-mono text-xs">{k}</span>, <span key="v" className="[overflow-wrap:anywhere]">{v}</span>]),
              ]}
            />
            <Privacy className="border-t pt-4" />
          </Section>
          <Trail app={g.appId} type="group" id={g.conversationId} />
        </div>
      </div>
    </>
  );
}

function SilenceAll({ group: g }: { group: Group }) {
  const { t } = useTranslation();
  const on = g.state === "GROUP_STATE_SILENCED";
  // The group changes before the dialog has closed, which goes on saying what
  // it did.
  const dialog = useDialog<"silence" | "speak">();
  const act = dialog.what ?? "silence";
  const Icon = on ? Mic : MicOff;
  return (
    <>
      <Button variant="outline" onClick={() => dialog.show(on ? "speak" : "silence")}>
        <Icon />
        {t(on ? "groups.speak.open" : "groups.silence.open")}
      </Button>
      <ReasonDialog
        key={dialog.key}
        open={dialog.open}
        onOpenChange={dialog.onOpenChange}
        title={t(`groups.${act}.title`, { name: g.name })}
        effects={[{ icon: act === "speak" ? Mic : MicOff, text: t(`groups.${act}.effect`) }, { icon: ScrollText, text: t("groups.silence.told") }]}
        confirm={t(`groups.${act}.open`)}
        done={t(`groups.${act}.done`)}
        onSubmit={(reason) => api.post(groupPath(g.appId, g.conversationId, ":setSilence"), { silenceAll: act === "silence", reason })}
      />
    </>
  );
}

function Disband({ group: g }: { group: Group }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  return (
    <ReasonDialog
      trigger={<Button variant="destructive"><FolderX />{t("groups.disband.open")}</Button>}
      title={t("groups.disband.title", { name: g.name })}
      effects={[
        { icon: Trash2, bad: true, text: t("groups.disband.effect", { count: g.memberCount, number: count(g.memberCount), messages: count(int(g.messageCount)) }) },
        { icon: ScrollText, text: t("groups.disband.copies") },
      ]}
      confirm={t("groups.disband.confirm")}
      done={t("groups.disband.done")}
      destructive
      onSubmit={async (reason) => {
        await api.post(groupPath(g.appId, g.conversationId, ":disband"), { reason });
        // The group's page is gone with it.
        void navigate({ to: "/apps/$app/groups", params: { app: g.appId }, replace: true });
      }}
    />
  );
}
