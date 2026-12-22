export interface Line {
  kind: "same" | "added" | "removed" | "gap";
  text: string;
}

// Longer texts than this are compared as a whole: the table below grows
// with the product of their lengths.
const most = 2000;

// diff compares two texts line by line, by their longest common
// subsequence.
export function diff(before: string[], after: string[]): Line[] {
  let head = 0;
  while (head < before.length && head < after.length && before[head] === after[head]) head++;
  let tail = 0;
  while (tail < before.length - head && tail < after.length - head && before[before.length - 1 - tail] === after[after.length - 1 - tail]) tail++;
  const a = before.slice(head, before.length - tail);
  const b = after.slice(head, after.length - tail);
  const same = (text: string): Line => ({ kind: "same", text });
  const out = before.slice(0, head).map(same);
  if (a.length > most || b.length > most) {
    out.push(...a.map((text): Line => ({ kind: "removed", text })), ...b.map((text): Line => ({ kind: "added", text })));
  } else {
    // common[i][j] is how many lines a from i and b from j share.
    const common = Array.from({ length: a.length + 1 }, () => new Uint16Array(b.length + 1));
    for (let i = a.length - 1; i >= 0; i--) for (let j = b.length - 1; j >= 0; j--) common[i][j] = a[i] === b[j] ? common[i + 1][j + 1] + 1 : Math.max(common[i + 1][j], common[i][j + 1]);
    let i = 0;
    let j = 0;
    while (i < a.length || j < b.length) {
      if (i < a.length && j < b.length && a[i] === b[j]) {
        out.push(same(a[i++]));
        j++;
      } else if (i < a.length && (j === b.length || common[i + 1][j] >= common[i][j + 1])) out.push({ kind: "removed", text: a[i++] });
      else out.push({ kind: "added", text: b[j++] });
    }
  }
  out.push(...before.slice(before.length - tail).map(same));
  return out;
}

export const changed = (lines: Line[]) => lines.some((l) => l.kind !== "same");

// fold leaves out what is the same but for a few lines around each change.
export function fold(lines: Line[], around = 3): Line[] {
  const near = lines.map((_, i) => lines.slice(Math.max(0, i - around), i + around + 1).some((l) => l.kind !== "same"));
  const out: Line[] = [];
  for (const [i, line] of lines.entries()) {
    if (near[i]) out.push(line);
    else if (out.at(-1)?.kind !== "gap") out.push({ kind: "gap", text: "" });
  }
  return out;
}
