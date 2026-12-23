import { entryButton, EntryPage } from "@luminyra/console/entry-page";
import { Button } from "@luminyra/console/ui/button";
import { LogOut } from "lucide-react";
import { useTranslation } from "react-i18next";

// NoAccess is what someone signed in at ward sees when bell turns them
// away: they hold none of the console's roles (bell's console.admin_roles
// and console.viewer_roles).
export function NoAccess({ message, onSignOut }: { message: string; onSignOut: () => void }) {
  const { t } = useTranslation();
  return (
    <EntryPage title={t("noAccess.title")} hint={message}>
      <Button className={entryButton} onClick={onSignOut}>
        <LogOut data-icon="inline-start" />
        {t("noAccess.signOut")}
      </Button>
    </EntryPage>
  );
}
