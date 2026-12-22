import { useMutation } from "@tanstack/react-query";
import { TriangleAlert } from "lucide-react";
import { type ReactElement, type ReactNode, useState } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";
import { cn } from "cn";

import { ErrorAlert } from "@/components/error-alert";
import { AlertDialog, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogMedia, AlertDialogTitle, AlertDialogTrigger } from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";

// ConfirmDialog asks before an action that cannot be undone or that
// reaches people. The trigger
// opens it, or the caller does through open and onOpenChange, as from a
// menu; the action's error shows in the dialog, which stays open.
export function ConfirmDialog({
  trigger,
  title,
  description,
  children,
  tone = "danger",
  confirmLabel,
  onConfirm,
  onDone,
  done,
  open: controlled,
  onOpenChange,
}: {
  trigger?: ReactElement;
  title?: string;
  description: string;
  // children stand between the question and the buttons, such as what
  // would change.
  children?: ReactNode;
  tone?: "danger" | "default";
  confirmLabel?: string;
  onConfirm: () => Promise<unknown>;
  onDone?: () => void;
  // done is said after it worked; null says nothing.
  done?: string | null;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
}) {
  const { t } = useTranslation();
  const [own, setOwn] = useState(false);
  const open = controlled ?? own;
  const setOpen = (next: boolean) => {
    setOwn(next);
    onOpenChange?.(next);
  };
  const action = useMutation({
    mutationFn: onConfirm,
    meta: { inline: true },
    onSuccess: () => {
      setOpen(false);
      if (done !== null) toast.success(done ?? t("common.done"));
      onDone?.();
    },
  });
  return (
    <AlertDialog
      open={open}
      onOpenChange={(next) => {
        if (next) action.reset();
        setOpen(next);
      }}
    >
      {trigger && <AlertDialogTrigger render={trigger} />}
      <AlertDialogContent className={cn(children && "max-h-[90svh] grid-rows-[auto_minmax(0,1fr)_auto] data-[size=default]:max-w-[calc(100%-2rem)] data-[size=default]:sm:max-w-3xl", children && action.error && "grid-rows-[auto_minmax(0,1fr)_auto_auto]")}>
        <AlertDialogHeader className="sm:grid-cols-[auto_1fr]">
          <AlertDialogMedia className={cn("size-10 rounded-full *:[svg:not([class*='size-'])]:size-5", tone === "danger" ? "bg-destructive/10 text-destructive" : "bg-brand-wash text-brand-ink")}>
            <TriangleAlert />
          </AlertDialogMedia>
          <AlertDialogTitle>{title ?? t("common.areYouSure")}</AlertDialogTitle>
          <AlertDialogDescription>{description}</AlertDialogDescription>
        </AlertDialogHeader>
        {children && <div className="flex min-h-0 flex-col gap-4 overflow-y-auto">{children}</div>}
        {/* Outside the part that scrolls, so that it is always seen. */}
        <ErrorAlert error={action.error} />
        <AlertDialogFooter>
          <AlertDialogCancel>{t("common.cancel")}</AlertDialogCancel>
          <Button variant={tone} disabled={action.isPending} onClick={() => action.mutate()}>
            {action.isPending && <Spinner />}
            {confirmLabel ?? t("common.delete")}
          </Button>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
