import { type Row, TimeChart } from "@luminyra/console/charts/time-chart";
import { useTranslation } from "react-i18next";

import type { DayCount } from "@/lib/api";
import { count, int } from "@/lib/format";

// Daily is how many messages were sent each day. It draws with Recharts, and so
// is a chunk of its own that the page does not wait for.
export function Daily({ days }: { days: DayCount[] }) {
  const { t } = useTranslation();
  return <TimeChart kind="bar" data={days.map((d): Row => ({ x: d.day, messages: int(d.count) }))} series={[{ key: "messages", label: t("overview.messages"), color: "var(--chart-solo)" }]} format={count} height={250} empty={t("overview.noMessages")} />;
}
