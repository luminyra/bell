import { LogOut } from "lucide-react";
import { useTranslation } from "react-i18next";

import { PassPage } from "@/components/pass-page";
import { Button } from "@/components/ui/button";

// NoAccess is what someone signed in at ward sees when bell turns them
// away: they hold none of the console's roles (bell's console.admin_roles
// and console.viewer_roles).
export function NoAccess({ message, onSignOut }: { message: string; onSignOut: () => void }) {
  const { t } = useTranslation();
  return (
    <PassPage title={t("noAccess.title")}>
      <div>
        <h1 className="text-title">{t("noAccess.title")}</h1>
        <p className="mt-2 text-sm text-muted-foreground">{message}</p>
      </div>
      <Button size="lg" onClick={onSignOut}>
        <LogOut data-icon="inline-start" />
        {t("noAccess.signOut")}
      </Button>
    </PassPage>
  );
}
