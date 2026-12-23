import { TriangleAlert } from "lucide-react";
import { useTranslation } from "react-i18next";

import { useChannelName } from "@/components/labels";
import { Raw } from "@/components/raw";
import type { Channel } from "@/lib/api";
import { problemOf } from "@/lib/problems";

// Problems lists what keeps a template from being published, in the
// console's language where it knows the problem, with bell's words under them.
export function Problems({ title, items }: { title: string; items: string[] }) {
  const { t, i18n } = useTranslation();
  const channelName = useChannelName();
  const words = (text: string) => {
    const known = problemOf(text);
    if (!known) return i18n.language.startsWith("zh") ? t("problem.other") : text;
    const [key, values] = known;
    const part = values.part && i18n.exists(`parts.${values.part}`) ? t(`parts.${values.part}` as "parts.body") : values.part;
    return t(`problem.${key}` as "problem.lacks", { ...values, channel: values.channel ? channelName(`CHANNEL_${values.channel.toUpperCase()}` as Channel) : "", part: part ?? "" });
  };
  return (
    <div className="mb-6 flex items-start gap-3 rounded-xl border bg-card px-5 py-4 text-sm" role="note">
      <TriangleAlert className="mt-0.5 size-4 shrink-0 text-warning" aria-hidden="true" />
      <div className="min-w-0 flex-1">
        <p className="font-medium">{title}</p>
        <ul className="mt-1 list-disc pl-4 text-muted-foreground">
          {items.map((p) => (
            <li key={p} className="break-words">{words(p)}</li>
          ))}
        </ul>
        <Raw className="mt-2">{items.join("\n")}</Raw>
      </div>
    </div>
  );
}
