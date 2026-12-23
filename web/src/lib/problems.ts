// bell says in English what keeps a template from being published. Known
// problems have a key of locales' problem group and what they name, so that
// the console words them in its language; null for one it does not know.

type Worded = [key: string, values: Record<string, string>];

const known: [RegExp, (m: RegExpExecArray) => Worded][] = [
  [/needs a name without spaces/, () => ["name", {}]],
  [/category "([^"]*)" is not in categories/, (m) => ["category", { name: m[1] }]],
  [/needs channels/, () => ["channels", {}]],
  [/unknown channel "([^"]*)"/, (m) => ["channel", { name: m[1] }]],
  [/fallback of (\S+) must be another channel/, (m) => ["fallbackSame", { channel: m[1] }]],
  [/fallbacks loop/, () => ["fallbackLoop", {}]],
  [/the wechat channel needs wechat\.template/, () => ["wechatTemplate", {}]],
  [/wechat\.params: "([^"]*)" must be a keyword/, (m) => ["wechatKeyword", { name: m[1] }]],
  [/the default locale lacks (?:.+\.)?([a-z]+)\.([a-z]+)$/, (m) => ["lacks", { channel: m[1], part: m[2] }]],
  [/"([^"]*)" is not a language tag/, (m) => ["language", { name: m[1] }]],
  [/(\S+) is worded twice/, (m) => ["twice", { name: m[1] }]],
];

export function problemOf(text: string): Worded | null {
  for (const [pattern, of] of known) {
    const m = pattern.exec(text);
    if (m) return of(m);
  }
  return null;
}
