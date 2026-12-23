import { initials, tintOf } from "@luminyra/console/lib/avatar";
import { cn } from "cn";

import type { App } from "@/lib/api";

const sizes = { xs: "size-5 rounded-md text-[0.6rem]", sm: "size-7 rounded-lg text-xs", md: "size-10 rounded-xl text-sm" } as const;

// AppMark stands for an app: its letters on a tint of its own, by its ID.
export function AppMark({ app, size = "md", className }: { app: Pick<App, "appId" | "name">; size?: keyof typeof sizes; className?: string }) {
  return (
    <span className={cn("grid shrink-0 place-items-center font-semibold", sizes[size], tintOf(app.appId), className)} aria-hidden="true">
      {initials(app.name)}
    </span>
  );
}
