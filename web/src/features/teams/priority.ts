export const PRIORITIES = ['5', '4', '3', '2', '1'] as const;
export type PriorityKey = (typeof PRIORITIES)[number];

/** Team label if set (non-blank), else the translated built-in default label. */
export function priorityLabel(
  labels: Record<string, string> | null | undefined,
  key: PriorityKey,
  defaultLabel: (key: PriorityKey) => string,
): string {
  const custom = labels?.[key]?.trim();
  return custom ? custom : defaultLabel(key);
}

/** Drops blank labels so the default label applies; used to build the PATCH body. */
export function cleanPriorityLabels(input: Record<string, string>): Record<string, string> {
  const out: Record<string, string> = {};
  for (const k of PRIORITIES) {
    const v = (input[k] ?? '').trim();
    if (v) out[k] = v;
  }
  return out;
}

/** The team's priorities as select keys, most urgent first; `extra` (an item's current one) is offered even when turned off. */
export function offeredPriorities(enabled: number[] | undefined, extra?: string): PriorityKey[] {
  return PRIORITIES.filter((k) => !enabled || enabled.includes(Number(k)) || k === extra);
}

/** `wanted` when the team offers it, else the closest one offered; the less urgent of two equally close ones. */
export function closestPriority(enabled: number[] | undefined, wanted: PriorityKey = '3'): PriorityKey {
  const distance = (k: PriorityKey) => Math.abs(Number(k) - Number(wanted));
  return offeredPriorities(enabled).sort((a, b) => distance(a) - distance(b) || Number(a) - Number(b))[0] ?? wanted;
}
