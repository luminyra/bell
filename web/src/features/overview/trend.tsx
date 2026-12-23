import { type Row, TimeChart } from "@luminyra/console/charts/time-chart";
import { useTranslation } from "react-i18next";

import { count } from "@/lib/format";
import { ends, type Slot } from "@/lib/spans";

const colors = { sent: "var(--success)", pending: "var(--warning)", failed: "var(--destructive)", notSent: "var(--chart-other)" } as const;

// Trend is the range slot by slot, each a bar in the four ways a delivery may
// stand. It draws with Recharts, and so is a chunk of its own that the page
// does not wait for.
export function Trend({ slots, label }: { slots: Slot[]; label: (since: string) => string }) {
  const { t } = useTranslation();
  return <TimeChart kind="bar" data={slots.map(({ since, ...n }): Row => ({ x: label(since), ...n }))} series={ends.map((key) => ({ key, label: t(`counts.${key}`), color: colors[key] }))} format={count} height={240} legend />;
}
