import { type Option, SelectDropdown } from "@luminyra/console/select-dropdown";

const any = "any";

// Pick is a filter that takes one of a few values, or any.
export function Pick<T extends string>({ label, all, items, value, onChange, className }: { label: string; all: string; items: (Option & { value: T })[]; value: T | undefined; onChange: (value: T | undefined) => void; className?: string }) {
  return <SelectDropdown aria-label={label} className={className} value={value ?? any} onChange={(v) => onChange(v === any ? undefined : (v as T))} items={[{ value: any, label: all }, ...items]} />;
}
