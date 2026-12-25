import { PageHeader } from "@luminyra/console/page-header";
import { useTranslation } from "react-i18next";

import { TodoList } from "./list";

// Todos is what waits for the operator in the platform's services, and what
// came of it.
export function Todos() {
  const { t } = useTranslation();
  return (
    <>
      <PageHeader title={t("nav.pages.todos")} description={t("todos.description")} />
      <TodoList />
    </>
  );
}
