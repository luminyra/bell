import { StatusPill, type Tone } from "@luminyra/console/cells";
import { ErrorAlert } from "@luminyra/console/error-alert";
import { useAction } from "@luminyra/console/lib/use-action";
import { Button, buttonVariants } from "@luminyra/console/ui/button";
import { Card } from "@luminyra/console/ui/card";
import { Skeleton } from "@luminyra/console/ui/skeleton";
import { When } from "@luminyra/console/when";
import { cn } from "cn";
import { ArrowUpRight, Check } from "lucide-react";
import { useTranslation } from "react-i18next";

import { TemplateTile } from "@/components/labels";
import { api, type InboxItem } from "@/lib/api";
import { todosQuery, usePages } from "@/lib/queries";
import { linkOf, todoState } from "@/lib/todo";

import { Notices } from "./notices";

const tones: Record<string, Tone> = { approved: "ok", upheld: "ok", denied: "bad", expired: "warn" };

// TodoList is the operator's items, the newest first. One that was settled, by
// whomever, or whose time is over, says so and leads nowhere.
export function TodoList() {
  const { t } = useTranslation();
  const { cursor, error, loading } = usePages(todosQuery);
  const read = useAction({ mutationFn: (ids: string[]) => api.post("inbox:markRead", { ids }) });
  const items = cursor.pages.flat();
  const unread = items.filter((i) => !i.readTime).map((i) => i.id);
  if (loading) return <Skeleton className="h-64 rounded-xl" role="status" aria-label={t("common.loading")} />;
  return (
    <div className="flex flex-col gap-3">
      <ErrorAlert error={error ?? read.error} />
      {!error && items.length === 0 && <Card className="items-center py-12 text-sm text-muted-foreground">{t("todos.none")}</Card>}
      {items.length > 0 && (
        <Card className="gap-0 py-0">
          <ul aria-label={t("nav.pages.todos")} className="divide-y">
            {items.map((i) => <Item key={i.id} item={i} onRead={() => !i.readTime && read.mutate([i.id])} />)}
          </ul>
        </Card>
      )}
      <div className="flex flex-wrap gap-2">
        {unread.length > 0 && <Button size="sm" variant="outline" disabled={read.isPending} onClick={() => read.mutate(unread)}><Check />{t("todos.readAll")}</Button>}
        {cursor.hasMore && <Button size="sm" variant="ghost" disabled={cursor.loading} onClick={() => void cursor.load()}>{t("todos.more")}</Button>}
      </div>
      <Notices />
    </div>
  );
}

function Item({ item, onRead }: { item: InboxItem; onRead: () => void }) {
  const { t, i18n } = useTranslation();
  const state = todoState(item);
  const link = state === "open" ? linkOf(item) : undefined;
  const outcome = state === "expired" ? "expired" : (item.outcome ?? "");
  return (
    <li className="flex items-start gap-3 px-4 py-4 sm:px-5">
      <TemplateTile name={item.template} className={state === "open" ? undefined : "opacity-60"} />
      <div className="flex min-w-0 flex-1 flex-col gap-1 text-sm">
        <p className={cn("text-pretty", state !== "open" ? "text-muted-foreground" : !item.readTime && "font-semibold")}>
          {!item.readTime && <span className="mr-2 inline-block size-2 rounded-full bg-primary align-middle"><span className="sr-only">{t("todos.unread")}</span></span>}
          {item.title}
        </p>
        {item.body && <p className="text-pretty text-muted-foreground">{item.body}</p>}
        <p className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
          <When value={item.createTime} ago />
          {state === "open" && item.expireTime && <span>{t("todos.until")} <When value={item.expireTime} /></span>}
          {item.closeTime && <span>{t("todos.closed")} <When value={item.closeTime} /></span>}
        </p>
      </div>
      {state !== "open" && <StatusPill tone={tones[outcome] ?? "off"}>{i18n.exists(`todos.outcome.${outcome}`) ? t(`todos.outcome.${outcome as "approved"}`) : outcome || t("todos.done")}</StatusPill>}
      {link && (
        <a href={link} target="_blank" rel="noreferrer" className={buttonVariants({ size: "sm", variant: "outline" })} onClick={onRead}>
          {t("todos.open")}
          <ArrowUpRight aria-hidden="true" />
        </a>
      )}
    </li>
  );
}
