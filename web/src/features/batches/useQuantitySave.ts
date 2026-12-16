import { useRef, useState } from 'react';
import { usePutItem } from '../../api/batches';
import type { Batch, Item } from '../../api/types';
import { itemToForm, toItemRequest } from './itemForm';
import { showResubmit, type Caller } from './rules';

/**
 * Saving a quantity edited inline in the items table: the last failed save, and the offer to resubmit
 * a returned item once its quantity is saved (as the edit dialog's "save and resubmit" does).
 */
export function useQuantitySave(batch: Batch, caller: Caller, items: Item[]) {
  const putItem = usePutItem();
  // The last failed save, kept apart from putItem's state so a later save of another row cannot hide it.
  // `after` is the number of saves started before it failed: only a later save of the same item clears it.
  const [error, setError] = useState<{ item: Item; error: unknown; after: number } | null>(null);
  const saves = useRef(0);
  const [savedReturned, setSavedReturned] = useState<Item | null>(null);

  const saveQuantity = (item: Item, quantity: number) => {
    const n = ++saves.current;
    // mutateAsync, not mutate with callbacks: those run only for the hook's latest call, so a failure could go unnoticed.
    const saving = putItem.mutateAsync({ item, body: toItemRequest({ ...itemToForm(item), quantity: String(quantity) }) });
    saving.then(
      (saved) => {
        setError((e) => (e?.item.id === saved.id && n > e.after ? null : e));
        if (showResubmit(saved, batch, caller)) setSavedReturned(saved);
      },
      (e: unknown) => setError({ item, error: e, after: saves.current }),
    );
    return saving;
  };
  /** An item was saved some other way (the edit dialog): its failed inline save no longer applies. */
  const clearError = (itemId: string) => setError((e) => (e?.item.id === itemId ? null : e));

  const offer = savedReturned && items.find((i) => i.id === savedReturned.id);
  const resubmitOffer = offer && showResubmit(offer, batch, caller) ? (offer.version >= savedReturned.version ? offer : savedReturned) : null;
  // Once the item is no longer returned (resubmitted elsewhere, rejected, gone), drop the offer so it cannot come back later.
  if (savedReturned && !resubmitOffer) setSavedReturned(null);
  const dismissOffer = () => setSavedReturned(null);

  return { saveQuantity, error, clearError, resubmitOffer, dismissOffer };
}
