import { useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import type { Batch, Item } from '../../api/types';
import { TO_PURCHASE, filterItems, type ItemFilters } from './filters';
import { canReview, inPurchasing, type Caller } from './rules';

export type OtherFilters = Omit<ItemFilters, 'status'>;

export const distinct = (xs: string[]) => [...new Set(xs.filter(Boolean))].sort();
/** Values present in the items, plus the chosen one if no item has it any more, so a select never shows "All" while filtering. */
export const withChosen = (values: string[], chosen: string | undefined) => (chosen && !values.includes(chosen) ? [...values, chosen] : values);

/** The search box and filters of a batch's items, and the items they leave. */
export function useItemFilters(batch: Batch, caller: Caller, items: Item[]) {
  const { t } = useTranslation('batches');
  const [others, setOthers] = useState<OtherFilters>({});
  const [search, setSearch] = useState('');
  const [chosen, setChosen] = useState<{ key: string; value: string[] } | null>(null);

  // The status filter starts where this caller works (pending for approvers (with items returned to them), approved-and-still-to-purchase for purchasers); once
  // chosen it sticks until the batch changes status, then the default for the new status applies again.
  const defaultStatus = canReview(batch, caller) ? ['pending', 'returned'] : caller.isPurchaser && inPurchasing(batch) ? [TO_PURCHASE] : [];
  const chosenKey = `${batch.status}:${defaultStatus.join(',')}`;
  const availableStatuses = [
    ...(items.some((i) => i.status === 'approved' && i.toPurchaseQuantity > 0) ? [TO_PURCHASE] : []),
    ...distinct(items.map((i) => i.status)),
  ];
  // The default applies only when some item has that status; otherwise the list would be empty while the select shows "All".
  const status = chosen && chosen.key === chosenKey ? chosen.value : defaultStatus.filter((s) => availableStatuses.includes(s));
  const setStatus = (v: string[]) => setChosen({ key: chosenKey, value: v });

  const statusLabel = (s: string) => (s === TO_PURCHASE ? t('filters.toPurchase') : t(`itemStatus.${s}`, { defaultValue: s }));
  // A chosen status stays listed after its last item moves on, so the list always shows the filter actually applied.
  const statusOptions = [...availableStatuses, ...status.filter((c) => !availableStatuses.includes(c))].map((s) => ({ value: s, label: statusLabel(s) }));

  const setOther = (k: keyof OtherFilters) => (v: string) => setOthers((f) => ({ ...f, [k]: v || undefined }));
  const activeCount = [...Object.values(others), status.length > 0].filter(Boolean).length;
  const clearFilters = () => { setOthers({}); setStatus([]); };

  const visible = useMemo(() => {
    const q = search.trim().toLowerCase();
    const filtered = filterItems(items, { ...others, status });
    return q ? filtered.filter((i) => [i.name, i.vendorName, i.sku].some((s) => s.toLowerCase().includes(q))) : filtered;
  }, [items, others, status, search]);

  return { search, setSearch, others, setOther, status, setStatus, statusOptions, activeCount, clearFilters, visible };
}
