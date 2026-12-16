import { Stack, Text } from '@chakra-ui/react';
import type { RowAction } from '@team6083/ui';
import type { TFunction } from 'i18next';
import type { ReactNode } from 'react';
import { LuBan, LuCheck, LuCopy, LuPencil, LuPlus, LuRotateCcw, LuTrash2, LuUndo2, LuX } from 'react-icons/lu';
import type { Batch, Item } from '../../api/types';
import {
  canAddRelatedItem, canCopyItem, canDeleteItem, canForceReject, canMarkExternal, canMarkUnpurchasable, canModifyItem, canReview, canUndoExternal, canUndoReview, canUndoUnpurchasable,
  showResubmit, type Caller,
} from './rules';

/** The confirmation dialog open for one item; at most one is open at a time. */
export type ItemDialog =
  | { kind: 'resubmit' | 'withdraw' | 'delete' | 'unpurchasable' | 'external' | 'force-reject'; item: Item }
  | { kind: 'decide'; item: Item; decision: 'return' | 'reject' }
  | { kind: 'undo'; item: Item; what: 'review' | 'unpurchasable' | 'external' };

/** The item form: editing `item`, or a new item (no `item`), maybe copied from or related to another. */
export interface ItemForm { item?: Item; copyFrom?: Item; relatedTo?: Item }

interface Context {
  batch: Batch;
  caller: Caller;
  items: Item[];
  t: TFunction<'batches'>;
  openDialog: (d: ItemDialog) => void;
  openForm: (f: ItemForm) => void;
  approve: (item: Item) => void;
}

const hinted = (label: string, hint: string): ReactNode => (
  <Stack gap="0">
    <span>{label}</span>
    <Text as="span" textStyle="xs" color="fg.muted">{hint}</Text>
  </Stack>
);

/** The actions in an item's row menu, in menu order. */
export function itemRowActions(it: Item, { batch, caller, items, t, openDialog, openForm, approve }: Context): RowAction[] {
  const out: RowAction[] = [];
  if (showResubmit(it, batch, caller)) {
    out.push({ value: 'resubmit', icon: <LuRotateCcw />, label: t('item.resubmit'), onSelect: () => openDialog({ kind: 'resubmit', item: it }) });
  }
  if (canAddRelatedItem(it, batch, caller)) {
    out.push({ value: 'add-related', icon: <LuPlus />, label: t('item.addRelated'), onSelect: () => openForm({ relatedTo: it }) });
  }
  if (canModifyItem(it, batch, caller)) {
    out.push({ value: 'edit', icon: <LuPencil />, label: t('common:actions.edit'), onSelect: () => openForm({ item: it }) });
  }
  // Never-reviewed items are deleted; the rest keep the withdraw flow.
  if (canDeleteItem(it, batch, caller)) {
    out.push({ value: 'delete', icon: <LuTrash2 />, label: t('item.delete'), danger: true, onSelect: () => openDialog({ kind: 'delete', item: it }) });
  } else if (canModifyItem(it, batch, caller)) {
    out.push({ value: 'withdraw', icon: <LuUndo2 />, label: t('item.withdraw'), danger: true, onSelect: () => openDialog({ kind: 'withdraw', item: it }) });
  }
  if (canMarkUnpurchasable(it, batch, caller)) {
    out.push({ value: 'unpurchasable', icon: <LuBan />, label: t('item.unpurchasable'), danger: true, onSelect: () => openDialog({ kind: 'unpurchasable', item: it }) });
  }
  if (canUndoUnpurchasable(it, batch, caller)) {
    out.push({ value: 'unpurchasable-undo', icon: <LuUndo2 />, label: t('item.unpurchasableUndo'), onSelect: () => openDialog({ kind: 'undo', item: it, what: 'unpurchasable' }) });
  }
  if (canMarkExternal(it, batch, caller)) {
    out.push({ value: 'external', icon: <LuCheck />, label: t('item.external'), onSelect: () => openDialog({ kind: 'external', item: it }) });
  }
  if (canUndoExternal(it, batch, caller)) {
    out.push({ value: 'external-undo', icon: <LuUndo2 />, label: t('item.externalUndo'), onSelect: () => openDialog({ kind: 'undo', item: it, what: 'external' }) });
  }
  if (canUndoReview(it, batch, caller)) {
    out.push({ value: 'review-undo', icon: <LuUndo2 />, label: t('item.undoReview'), onSelect: () => openDialog({ kind: 'undo', item: it, what: 'review' }) });
  }
  if (canReview(batch, caller) && it.status === 'pending') {
    out.push({ value: 'approve', icon: <LuCheck />, label: hinted(t('review.approveItem'), t('review.approveHint')), onSelect: () => approve(it) });
    out.push({ value: 'return', icon: <LuUndo2 />, label: hinted(t('review.return'), t('review.returnHint')), onSelect: () => openDialog({ kind: 'decide', item: it, decision: 'return' }) });
    out.push({ value: 'reject', icon: <LuX />, label: hinted(t('review.reject'), t('review.rejectHint')), danger: true, onSelect: () => openDialog({ kind: 'decide', item: it, decision: 'reject' }) });
  }
  // Pending items are rejected with the review decision above; force-reject is for returned items that wait for the requester.
  if (canForceReject(it, batch, caller) && it.status === 'returned') {
    out.push({ value: 'force-reject', icon: <LuX />, label: hinted(t('review.forceReject'), t('review.forceRejectHint')), danger: true, onSelect: () => openDialog({ kind: 'force-reject', item: it }) });
  }
  if (canCopyItem(batch, caller, items) && (batch.status !== 'reviewing' || it.status === 'withdrawn')) {
    out.push({ value: 'copy', icon: <LuCopy />, label: t('item.copy'), onSelect: () => openForm({ copyFrom: it }) });
  }
  return out;
}
