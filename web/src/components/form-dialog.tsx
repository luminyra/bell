import { ErrorAlert } from "@luminyra/console/error-alert";
import { Button } from "@luminyra/console/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DialogTrigger } from "@luminyra/console/ui/dialog";
import { FieldGroup } from "@luminyra/console/ui/field";
import { Spinner } from "@luminyra/console/ui/spinner";
import { useMutation } from "@tanstack/react-query";
import { cn } from "cn";
import { type ReactElement, type ReactNode, useId } from "react";
import type { FieldValues, UseFormReturn } from "react-hook-form";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

// FormDialog is a react-hook-form form in a dialog. Submitting validates
// the form, runs onSubmit and, when it succeeds, closes the dialog with a
// short confirmation; when it fails, the dialog stays open and says why.
// The trigger, when given, opens it; either way the caller resets the
// form in onOpenChange as the dialog opens.
export function FormDialog<T extends FieldValues, R>({
  form,
  trigger,
  open,
  onOpenChange,
  onSubmit,
  title,
  description,
  submitLabel,
  cancelLabel,
  done,
  stay,
  note,
  wide,
  destructive,
  children,
}: {
  form: UseFormReturn<T, unknown, R>;
  trigger?: ReactElement;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onSubmit: (values: R) => Promise<unknown>;
  title: string;
  description?: ReactNode;
  submitLabel?: string;
  cancelLabel?: string;
  // done is the confirmation shown after a successful submit; null shows none.
  done?: string | null;
  // stay keeps the dialog open after a success, which it shows itself.
  stay?: boolean;
  // note is what a dialog that stays says after a success.
  note?: ReactNode;
  wide?: boolean;
  destructive?: boolean;
  children: ReactNode;
}) {
  const { t } = useTranslation();
  const id = useId();
  const submit = useMutation({
    mutationFn: onSubmit,
    meta: { inline: true },
    onSuccess: () => {
      if (!stay) onOpenChange(false);
      const note = done === undefined ? t("common.saved") : done;
      if (note) toast.success(note);
    },
  });
  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (next) submit.reset();
        onOpenChange(next);
      }}
    >
      {trigger && <DialogTrigger render={trigger} />}
      <DialogContent className={cn("max-h-[90svh] grid-rows-[auto_minmax(0,1fr)_auto]", (submit.error || note) && "grid-rows-[auto_minmax(0,1fr)_auto_auto]", wide ? "sm:max-w-3xl" : "sm:max-w-lg")}>
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          {description && <DialogDescription>{description}</DialogDescription>}
        </DialogHeader>
        <form id={id} noValidate onSubmit={form.handleSubmit((values) => submit.mutate(values))} className="-mx-6 overflow-y-auto px-6 py-1">
          <FieldGroup className="gap-5">
            {children}
          </FieldGroup>
        </form>
        {/* Outside the part that scrolls, so that a phone shows it too. */}
        {submit.error ? <ErrorAlert error={submit.error} /> : note}
        <DialogFooter>
          <DialogClose render={<Button variant="ghost" />}>{cancelLabel ?? t("common.cancel")}</DialogClose>
          <Button type="submit" form={id} variant={destructive ? "danger" : "default"} disabled={submit.isPending}>
            {submit.isPending && <Spinner />}
            {submitLabel ?? t("common.save")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
