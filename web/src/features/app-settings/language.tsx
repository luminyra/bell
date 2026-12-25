import { ComboboxDropdown } from "@luminyra/console/combobox-dropdown";

import { languageName } from "@/lib/format";

const tags = ["zh-CN", "zh-TW", "zh-HK", "en", "ja", "ko", "de", "es", "fr", "id", "it", "ms", "nl", "pl", "pt-BR", "ru", "th", "tr", "vi"];

// Language picks the language of those who chose none.
export function Language({ id, value, onChange, title, disabled }: { id?: string; value: string; onChange: (v: string) => void; title?: string; disabled?: boolean }) {
  const all = tags.includes(value) || !value ? tags : [value, ...tags];
  return <ComboboxDropdown id={id} aria-label={title} disabled={disabled} value={value} onChange={(v) => v && onChange(v)} items={all.map((l) => ({ value: l, label: languageName(l), detail: l }))} />;
}
