import { TriangleAlert } from "lucide-react";
import { useTranslation } from "react-i18next";

import { Raw } from "@/components/raw";

// Broken says that bell cannot use a channel's live settings, and what sends
// in their place.
export function Broken({ problem, version = 0, inUse = 0 }: { problem?: string; version?: number; inUse?: number }) {
  const { t } = useTranslation();
  if (!problem) return null;
  return (
    <div role="status" className="flex gap-2.5 rounded-lg border border-destructive/30 bg-destructive/5 px-3 py-2.5 text-sm">
      <TriangleAlert className="mt-0.5 size-4 shrink-0 text-destructive" aria-hidden="true" />
      <div className="min-w-0 flex-1">
        <p className="text-pretty">
          <span className="font-medium">{t("channels.broken", { version })}</span> {inUse ? t("channels.brokenKept", { version: inUse }) : t("channels.brokenWaits")}
        </p>
        <Raw className="mt-1">{problem}</Raw>
      </div>
    </div>
  );
}
