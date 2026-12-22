// splitList reads a comma- or space-separated list.
export function splitList(text: string): string[] {
  return text.split(/[,\s]+/).filter(Boolean);
}
