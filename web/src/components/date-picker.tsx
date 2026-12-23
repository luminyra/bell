import { useMediaQuery } from "@luminyra/console/lib/use-media-query";
import { Button } from "@luminyra/console/ui/button";
import { Calendar } from "@luminyra/console/ui/calendar";
import { Popover, PopoverContent, PopoverTrigger } from "@luminyra/console/ui/popover";
import { CalendarDays, X } from "lucide-react";
import { useState } from "react";
import type { DateRange, Locale } from "react-day-picker";
import { enUS, zhCN } from "react-day-picker/locale";
import { useTranslation } from "react-i18next";

import { fromDay, toDay } from "@/lib/format";

function useCalendarLocale(): Locale {
  const { i18n } = useTranslation();
  return i18n.resolvedLanguage === "zh" ? zhCN : enUS;
}

function label(day: string, locale: Locale): string {
  return fromDay(day).toLocaleDateString(locale.code, { year: "numeric", month: "short", day: "numeric" });
}

// DateRangePicker picks a range of days, inclusive, or none, from a
// calendar in a popover; days after the last one allowed stay off.
export function DateRangePicker({ from = "", to = "", onChange, last, placeholder, label: name }: { from?: string; to?: string; onChange: (from?: string, to?: string) => void; last?: string; placeholder: string; label: string }) {
  const { t } = useTranslation();
  const locale = useCalendarLocale();
  const wide = useMediaQuery("(min-width: 640px)");
  const [open, setOpen] = useState(false);
  const [draft, setDraft] = useState<DateRange>();
  const picked = from || to;
  const chosen = picked ? { from: from ? fromDay(from) : undefined, to: to ? fromDay(to) : undefined } : undefined;
  return (
    <div className="relative">
      <Popover
        open={open}
        onOpenChange={(next) => {
          setDraft(undefined);
          setOpen(next);
        }}
      >
        <PopoverTrigger render={<Button variant="outline" aria-label={name} data-empty={!picked} className="w-full justify-start pr-9 font-normal data-[empty=true]:text-muted-foreground" />}>
          <CalendarDays />
          <span className="truncate tabular-nums">{picked ? `${from ? label(from, locale) : ""} – ${to ? label(to, locale) : ""}` : placeholder}</span>
        </PopoverTrigger>
        <PopoverContent className="w-auto p-0" align="start" aria-label={name}>
          <Calendar
            mode="range"
            locale={locale}
            numberOfMonths={wide ? 2 : 1}
            defaultMonth={chosen?.from}
            selected={draft ?? chosen}
            disabled={last ? { after: fromDay(last) } : undefined}
            onSelect={(range, day) => {
              // The first click starts a new range; the second ends it.
              if (!draft) {
                setDraft({ from: day, to: undefined });
                return;
              }
              const start = range?.from ?? day;
              onChange(toDay(start), toDay(range?.to ?? start));
              setDraft(undefined);
              setOpen(false);
            }}
          />
        </PopoverContent>
      </Popover>
      {picked && (
        <Button variant="ghost" size="icon-xs" aria-label={t("common.clear")} onClick={() => onChange()} className="absolute top-1/2 right-1.5 -translate-y-1/2">
          <X />
        </Button>
      )}
    </div>
  );
}
