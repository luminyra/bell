import { Booting } from "@luminyra/console/booting";
import { Button } from "@luminyra/console/ui/button";
import { LogOut } from "lucide-react";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";

import { todosQuery, usePages } from "@/lib/queries";

import { TodoList } from "./list";

// TodosAlone is the console of someone without a role in bell: what waits for
// them in other services, such as a report in lark, and nothing of bell. Without
// any it is none.
export function TodosAlone({ onSignOut, none }: { onSignOut: () => void; none: ReactNode }) {
  const { t } = useTranslation();
  const list = usePages(todosQuery);
  if (list.loading) return <Booting />;
  if (list.error || !list.cursor.pages[0]?.length) return none;
  return (
    <main className="mx-auto flex min-h-svh max-w-3xl flex-col gap-5 px-4 py-8 sm:py-12">
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex min-w-0 flex-col gap-1">
          <h1 className="text-2xl font-semibold">{t("nav.pages.todos")}</h1>
          <p className="text-sm text-pretty text-muted-foreground">{t("todos.alone")}</p>
        </div>
        <Button variant="outline" onClick={onSignOut}><LogOut data-icon="inline-start" />{t("noAccess.signOut")}</Button>
      </header>
      <TodoList />
    </main>
  );
}
