import type { Item } from '../../api/types';
import { FULFILLMENT_ORDER, STATUS_ORDER } from './ItemsTable';

/** The ways to group items; not grouped is null. */
export const GROUP_BYS = ['priority', 'requester', 'subgroup', 'vendor', 'status'] as const;
export type GroupBy = (typeof GROUP_BYS)[number];

const STORAGE_KEY = 'procurement-hub.items.groupBy';

/** The stored choice, or null (not grouped) when there is none, it is unknown or storage is unavailable. */
export function loadGroupBy(): GroupBy | null {
  try {
    const v = window.localStorage.getItem(STORAGE_KEY);
    return GROUP_BYS.find((g) => g === v) ?? null;
  } catch {
    return null;
  }
}

export function saveGroupBy(by: GroupBy | null) {
  try {
    if (by) window.localStorage.setItem(STORAGE_KEY, by);
    else window.localStorage.removeItem(STORAGE_KEY);
  } catch {
    // The choice just is not remembered.
  }
}

/** The group an item belongs to; '' is the group of items without a value. While purchasing, status groups are fulfillments. */
export function groupKey(by: GroupBy, item: Item, purchasing: boolean): string {
  switch (by) {
    case 'subgroup': return item.subgroupId;
    case 'requester': return item.requesterId;
    case 'priority': return String(item.priority);
    case 'vendor': return item.vendorName;
    case 'status': return (purchasing ? item.fulfillment : item.status) ?? '';
  }
}

/** The items stably sorted by group (the table shows groups in the order its rows come): priority P1 first, status in workflow order, the rest by label; empty last. */
export function orderByGroup(items: Item[], by: GroupBy | null, purchasing: boolean, labelOf: (key: string) => string): Item[] {
  if (!by) return items;
  const rank = (key: string): number => {
    if (by === 'priority') return Number(key);
    return (purchasing ? (FULFILLMENT_ORDER as string[]) : (STATUS_ORDER as string[])).indexOf(key);
  };
  const keyed = items.map((item) => ({ item, key: groupKey(by, item, purchasing) }));
  keyed.sort((a, b) => {
    if (!a.key || !b.key) return Number(!a.key) - Number(!b.key);
    if (a.key === b.key) return 0;
    if (by === 'priority' || by === 'status') return rank(a.key) - rank(b.key);
    return labelOf(a.key).localeCompare(labelOf(b.key));
  });
  return keyed.map((k) => k.item);
}
