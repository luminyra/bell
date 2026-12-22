import { useMemo } from "react";
import { useTranslation } from "react-i18next";
import { cn } from "cn";

import { changed, diff, fold } from "@/lib/diff";

const marks = { same: " ", added: "+", removed: "−", gap: "⋯" } as const;

// DiffView shows what differs between two texts, line by line, with a few
// lines around each change.
export function DiffView({ before, after, className }: { before: string[]; after: string[]; className?: string }) {
  const { t } = useTranslation();
  const lines = useMemo(() => diff(before, after), [before, after]);
  if (!changed(lines)) return <p className="text-sm text-muted-foreground">{t("diff.same")}</p>;
  return (
    <div className={cn("overflow-x-auto rounded-xl border bg-card py-2 font-mono text-xs leading-5", className)} role="group" aria-label={t("diff.label")} tabIndex={0}>
      <table className="w-full border-collapse">
        <tbody>
          {fold(lines).map((l, i) => (
            <tr key={i} className={cn(l.kind === "added" && "bg-success/10", l.kind === "removed" && "bg-destructive/10", l.kind === "gap" && "text-muted-foreground")}>
              <td className={cn("w-8 pr-2 pl-3 align-top select-none", l.kind === "added" ? "text-success" : l.kind === "removed" ? "text-destructive" : "text-muted-foreground")}>
                {marks[l.kind]}
                {(l.kind === "added" || l.kind === "removed") && <span className="sr-only">{t(`diff.${l.kind}`)}</span>}
              </td>
              <td className="pr-3 break-words whitespace-pre-wrap">{l.text || " "}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
