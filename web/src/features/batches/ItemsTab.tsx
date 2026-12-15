import { Alert, Badge, Button, Card, CloseButton, Group, HStack, Menu, Portal, Stack, Text } from '@chakra-ui/react';
import { FilterMultiSelect, FilterSelect } from '../../components/FilterSelect';
import { EmptyState, FilterBar, SelectionBar, type RowAction } from '@team6083/ui';
import { useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { LuBan, LuCheck, LuCopy, LuPackageOpen, LuPencil, LuPlus, LuRotateCcw, LuRows3, LuSearchX, LuTrash2, LuUndo2, LuX } from 'react-icons/lu';
import { useDeleteItem, useItemAction, usePutItem, useReview } from '../../api/batches';
import { useMeta } from '../../api/meta';
import { useReferenceRates } from '../../api/vendors';
import type { Batch, Item, Team } from '../../api/types';
import { ErrorAlert } from '../../components/ErrorAlert';
import { ReasonModal } from '../../components/ReasonModal';
import { PRIORITIES, priorityLabel } from '../teams/priority';
import { EstimateSummary, formatEstimate, useEstimateText } from './EstimateSummary';
import { ResubmitDialog } from './ResubmitDialog';
import { ItemFormModal } from './ItemFormModal';
import { ItemsTable } from './ItemsTable';
import { GROUP_BYS, groupKey, loadGroupBy, orderByGroup, saveGroupBy, type GroupBy } from './grouping';
import { itemToForm, toItemRequest } from './itemForm';
import { TO_PURCHASE, countsTowardEstimate, filterItems, type ItemFilters } from './filters';
import { ReviewBar } from './ReviewBar';
import {
  canAdmin, canAddItem, canAddRelatedItem, canCopyItem, canDeleteItem, canForceReject, canMarkExternal, canMarkUnpurchasable, canModifyItem, canReview, canUndoExternal, canUndoReview, canUndoUnpurchasable,
  inPurchasing, isMember, showResubmit, type Caller,
} from './rules';

interface Props {
  batch: Batch;
  team: Team | undefined;
  caller: Caller;
  items: Item[];
  nameOf: (id: string) => string;
  defaultSubgroupId: string;
}

const distinct = (xs: string[]) => [...new Set(xs.filter(Boolean))].sort();
/** Values present in the items, plus the chosen one if no item has it any more, so a select never shows "All" while filtering. */
const withChosen = (values: string[], chosen: string | undefined) => (chosen && !values.includes(chosen) ? [...values, chosen] : values);

export function ItemsTab({ batch, team, caller, items, nameOf, defaultSubgroupId }: Props) {
  const { t } = useTranslation('batches');
  // The status filter starts where this caller works (pending for approvers (with items returned to them), approved-and-still-to-purchase for purchasers); once
  // chosen it sticks until the batch changes status, then the default for the new status applies again.
  const defaultStatus = canReview(batch, caller) ? ['pending', 'returned'] : caller.isPurchaser && inPurchasing(batch) ? [TO_PURCHASE] : [];
  const statusLabel = (s: string) => (s === TO_PURCHASE ? t('filters.toPurchase') : t(`itemStatus.${s}`, { defaultValue: s }));
  const availableStatuses = [
    ...(items.some((i) => i.status === 'approved' && i.toPurchaseQuantity > 0) ? [TO_PURCHASE] : []),
    ...distinct(items.map((i) => i.status)),
  ];
  const [others, setOthers] = useState<Omit<ItemFilters, 'status'>>({});
  const [search, setSearch] = useState('');
  const [chosen, setChosen] = useState<{ key: string; value: string[] } | null>(null);
  // The default applies only when some item has that status; otherwise the list would be empty while the select shows "All".
  const status = chosen && chosen.key === `${batch.status}:${defaultStatus.join(',')}`
    ? chosen.value
    : defaultStatus.filter((s) => availableStatuses.includes(s));
  // Grouping is a display choice, not a filter: it stays when the filters are cleared and is remembered across visits.
  const [groupChoice, setGroupChoice] = useState<GroupBy>(loadGroupBy);
  const [picked, setPicked] = useState<string[]>([]);
  const [editing, setEditing] = useState<Item | 'new' | null>(null);
  const [withdrawing, setWithdrawing] = useState<Item | null>(null);
  const [deleting, setDeleting] = useState<Item | null>(null);
  const [unbuyable, setUnbuyable] = useState<Item | null>(null);
  const [externalizing, setExternalizing] = useState<Item | null>(null);
  const [forcing, setForcing] = useState<Item | null>(null);
  const [deciding, setDeciding] = useState<{ item: Item; decision: 'return' | 'reject' } | null>(null);
  const review = useReview(batch.id);
  const [undoing, setUndoing] = useState<{ item: Item; what: 'review' | 'unpurchasable' | 'external' } | null>(null);
  const [copyFrom, setCopyFrom] = useState<Item | null>(null);
  const [relatedTo, setRelatedTo] = useState<Item | null>(null);
  const [resubmitting, setResubmitting] = useState<Item | null>(null);
  const action = useItemAction();
  const remove = useDeleteItem();
  const putItem = usePutItem();
  // The last failed inline quantity save, kept apart from putItem's state so a later save of another row cannot hide it.
  // `after` is the number of saves started before it failed: only a later save of the same item clears it.
  const [qtyError, setQtyError] = useState<{ item: Item; error: unknown; after: number } | null>(null);
  const qtySaves = useRef(0);
  // A returned item saved inline: offer to resubmit it, as the edit dialog's "save and resubmit" does.
  const [savedReturned, setSavedReturned] = useState<Item | null>(null);
  const saveQuantity = (item: Item, quantity: number) => {
    const n = ++qtySaves.current;
    // mutateAsync, not mutate with callbacks: those run only for the hook's latest call, so a failure could go unnoticed.
    const saving = putItem.mutateAsync({ item, body: toItemRequest({ ...itemToForm(item), quantity: String(quantity) }) });
    saving.then(
      (saved) => {
        setQtyError((e) => (e?.item.id === saved.id && n > e.after ? null : e));
        if (showResubmit(saved, batch, caller)) setSavedReturned(saved);
      },
      (error: unknown) => setQtyError({ item, error, after: qtySaves.current }),
    );
    return saving;
  };
  const offer = savedReturned && items.find((i) => i.id === savedReturned.id);
  const resubmitOffer = offer && showResubmit(offer, batch, caller) ? (offer.version >= savedReturned.version ? offer : savedReturned) : null;
  // Once the item is no longer returned (resubmitted elsewhere, rejected, gone), drop the offer so it cannot come back later.
  if (savedReturned && !resubmitOffer) setSavedReturned(null);
  const internal = isMember(caller) || caller.isSystemAdmin;

  const visible = useMemo(() => {
    const q = search.trim().toLowerCase();
    const filtered = filterItems(items, { ...others, status });
    return q ? filtered.filter((i) => [i.name, i.vendorName, i.sku].some((s) => s.toLowerCase().includes(q))) : filtered;
  }, [items, others, status, search]);
  const purchasing = inPurchasing(batch);
  const groupBy: GroupBy = groupChoice === 'requester' && !internal ? 'none' : groupChoice;
  const subgroupName = (id: string) => team?.subgroups.find((g) => g.id === id)?.name ?? '—';
  const groupName = (key: string): string => {
    if (!key) return '—';
    switch (groupBy) {
      case 'subgroup': return subgroupName(key);
      case 'requester': return nameOf(key);
      case 'priority': return `P${key} - ${priorityLabel(team?.priorityLabels, key as (typeof PRIORITIES)[number], (k) => t(`teams:priority.default.${k}`))}`;
      case 'status': return t(`${purchasing ? 'fulfillment' : 'itemStatus'}.${key}`, { defaultValue: key });
      default: return key;
    }
  };
  const grouped = useMemo(() => orderByGroup(visible, groupBy, purchasing, groupName), [visible, groupBy, purchasing, team, nameOf]); // eslint-disable-line react-hooks/exhaustive-deps
  const selected = visible.filter((i) => picked.includes(i.id));
  const rates = useReferenceRates().data ?? [];
  const selectedEstimate = useEstimateText(selected, rates);
  const baseCurrency = useMeta().data?.baseCurrency ?? '';
  const chooseGroup = (v: string) => { const by = GROUP_BYS.find((g) => g === v) ?? 'none'; setGroupChoice(by); saveGroupBy(by); };
  const set = (k: keyof Omit<ItemFilters, 'status'>) => (v: string) => setOthers((f) => ({ ...f, [k]: v || undefined }));
  const setStatus = (v: string[]) => setChosen({ key: `${batch.status}:${defaultStatus.join(',')}`, value: v });
  const decidable = selected.filter((i) => i.status === 'pending');
  const clearSelection = () => setPicked([]);
  const activeCount = [...Object.values(others), status.length > 0].filter(Boolean).length;
  const clearFilters = () => { setOthers({}); setStatus([]); };
  // A chosen status stays listed after its last item moves on, so the list always shows the filter actually applied.
  const statusOptions = [...availableStatuses, ...status.filter((c) => !availableStatuses.includes(c))].map((s) => ({ value: s, label: statusLabel(s) }));

  const hinted = (label: string, hint: string) => (
    <Stack gap="0">
      <span>{label}</span>
      <Text as="span" textStyle="xs" color="fg.muted">{hint}</Text>
    </Stack>
  );
  const rowActions = (it: Item): RowAction[] => {
    const out: RowAction[] = [];
    if (showResubmit(it, batch, caller)) {
      out.push({ value: 'resubmit', icon: <LuRotateCcw />, label: t('item.resubmit'), onSelect: () => { action.reset(); setResubmitting(it); } });
    }
    if (canAddRelatedItem(it, batch, caller)) {
      out.push({ value: 'add-related', icon: <LuPlus />, label: t('item.addRelated'), onSelect: () => { setCopyFrom(null); setRelatedTo(it); setEditing('new'); } });
    }
    if (canModifyItem(it, batch, caller)) {
      out.push({ value: 'edit', icon: <LuPencil />, label: t('common:actions.edit'), onSelect: () => setEditing(it) });
    }
    // Never-reviewed items are deleted; the rest keep the withdraw flow.
    if (canDeleteItem(it, batch, caller)) {
      out.push({ value: 'delete', icon: <LuTrash2 />, label: t('item.delete'), danger: true, onSelect: () => { remove.reset(); setDeleting(it); } });
    } else if (canModifyItem(it, batch, caller)) {
      out.push({ value: 'withdraw', icon: <LuUndo2 />, label: t('item.withdraw'), danger: true, onSelect: () => { action.reset(); setWithdrawing(it); } });
    }
    if (canMarkUnpurchasable(it, batch, caller)) {
      out.push({ value: 'unpurchasable', icon: <LuBan />, label: t('item.unpurchasable'), danger: true, onSelect: () => { action.reset(); setUnbuyable(it); } });
    }
    if (canUndoUnpurchasable(it, batch, caller)) {
      out.push({ value: 'unpurchasable-undo', icon: <LuUndo2 />, label: t('item.unpurchasableUndo'), onSelect: () => { action.reset(); setUndoing({ item: it, what: 'unpurchasable' }); } });
    }
    if (canMarkExternal(it, batch, caller)) {
      out.push({ value: 'external', icon: <LuCheck />, label: t('item.external'), onSelect: () => { action.reset(); setExternalizing(it); } });
    }
    if (canUndoExternal(it, batch, caller)) {
      out.push({ value: 'external-undo', icon: <LuUndo2 />, label: t('item.externalUndo'), onSelect: () => { action.reset(); setUndoing({ item: it, what: 'external' }); } });
    }
    if (canUndoReview(it, batch, caller)) {
      out.push({ value: 'review-undo', icon: <LuUndo2 />, label: t('item.undoReview'), onSelect: () => { action.reset(); setUndoing({ item: it, what: 'review' }); } });
    }
    if (canReview(batch, caller) && it.status === 'pending') {
      out.push({ value: 'approve', icon: <LuCheck />, label: hinted(t('review.approveItem'), t('review.approveHint')), onSelect: () => { review.reset(); review.mutate({ decisions: [{ itemId: it.id, decision: 'approve', version: it.version }] }); } });
      out.push({ value: 'return', icon: <LuUndo2 />, label: hinted(t('review.return'), t('review.returnHint')), onSelect: () => { review.reset(); setDeciding({ item: it, decision: 'return' }); } });
      out.push({ value: 'reject', icon: <LuX />, label: hinted(t('review.reject'), t('review.rejectHint')), danger: true, onSelect: () => { review.reset(); setDeciding({ item: it, decision: 'reject' }); } });
    }
    // Pending items are rejected with the review decision above; force-reject is for returned items that wait for the requester.
    if (canForceReject(it, batch, caller) && it.status === 'returned') {
      out.push({ value: 'force-reject', icon: <LuX />, label: hinted(t('review.forceReject'), t('review.forceRejectHint')), danger: true, onSelect: () => { action.reset(); setForcing(it); } });
    }
    if (canCopyItem(batch, caller, items) && (batch.status !== 'reviewing' || it.status === 'withdrawn')) {
      out.push({ value: 'copy', icon: <LuCopy />, label: t('item.copy'), onSelect: () => { setCopyFrom(it); setEditing('new'); } });
    }
    return out;
  };
  const anyActions = items.some((i) => rowActions(i).length > 0);

  const undoLabel = undoing?.what === 'review' ? t('item.undoReview') : undoing?.what === 'external' ? t('item.externalUndo') : t('item.unpurchasableUndo');
  return (
    <Stack gap="4">
      <FilterBar
        mb="0"
        // The popover sits beside the button so it does not cover the table; FilterBar keeps it in place while the button's count badge appears.
        positioning={{ placement: 'right-start' }}
        search={{ value: search, onChange: setSearch, placeholder: t('filters.searchItems') }}
        activeCount={activeCount}
        onClear={clearFilters}
        actions={(
          <>
            <HStack gap="1">
              <Menu.Root positioning={{ placement: 'bottom-end' }}>
                <Group attached>
                  <Menu.Trigger asChild>
                    <Button size="sm" variant="outline">
                      <LuRows3 />
                      {groupBy === 'none' ? t('grouping.button') : t('grouping.buttonSet', { option: t(`item.${groupBy}`) })}
                    </Button>
                  </Menu.Trigger>
                  {groupBy !== 'none' && <CloseButton size="sm" variant="outline" aria-label={t('grouping.remove')} onClick={() => chooseGroup('none')} />}
                </Group>
                <Portal>
                  <Menu.Positioner>
                    <Menu.Content>
                      <Menu.RadioItemGroup value={groupBy} onValueChange={(e) => chooseGroup(e.value)}>
                        {GROUP_BYS.filter((g) => (g !== 'requester' || internal)).map((g) => (
                          <Menu.RadioItem key={g} value={g}>
                            {g === "none" ? t('grouping.none') : t(`item.${g}`)}
                            <Menu.ItemIndicator />
                          </Menu.RadioItem>
                        ))}
                      </Menu.RadioItemGroup>
                    </Menu.Content>
                  </Menu.Positioner>
                </Portal>
              </Menu.Root>
            </HStack>
            {canAddItem(batch, caller) && (
              <Button size="sm" onClick={() => { setCopyFrom(null); setRelatedTo(null); setEditing('new'); }}>
                <LuPlus />
                {t('item.add')}
              </Button>
            )}
          </>
        )}
      >
        <FilterMultiSelect label={t('item.status')} placeholder={t('filters.all')} value={status} onChange={setStatus} options={statusOptions} />
        <FilterSelect label={t('item.subgroup')} value={others.subgroup} onChange={set('subgroup')} allLabel={t('filters.all')} options={withChosen(distinct(items.map((i) => i.subgroupId)), others.subgroup).map((id) => ({ value: id, label: team?.subgroups.find((g) => g.id === id)?.name ?? '—' }))} />
        {internal && (
          <FilterSelect label={t('item.requester')} value={others.requester} onChange={set('requester')} allLabel={t('filters.all')} options={withChosen(distinct(items.map((i) => i.requesterId)), others.requester).map((id) => ({ value: id, label: nameOf(id) }))} />
        )}
        <FilterSelect label={t('item.priority')} value={others.priority} onChange={set('priority')} allLabel={t('filters.all')} options={PRIORITIES.map((p) => ({ value: p, label: `P${p} - ${priorityLabel(team?.priorityLabels, p, (k) => t(`teams:priority.default.${k}`))}` }))} />
        <FilterSelect label={t('item.vendor')} value={others.vendor} onChange={set('vendor')} allLabel={t('filters.all')} options={withChosen(distinct(items.map((i) => i.vendorName)), others.vendor).map((o) => ({ value: o, label: o }))} />
      </FilterBar>

      {internal && batch.status === 'reviewing' && !canReview(batch, caller) && <Text color="fg.muted">{t('review.readOnly')}</Text>}

      <ErrorAlert error={!deciding && review.variables?.decisions[0]?.decision === 'approve' ? review.error : null} items={items} />
      <ErrorAlert error={qtyError?.error} invalidText={qtyError && t('item.quantityInvalid', { seq: qtyError.item.seqNo, name: qtyError.item.name })} />
      {resubmitOffer && (
        <Alert.Root status="info" alignItems="center">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Description>{t('item.quantitySavedReturned', { seq: resubmitOffer.seqNo, name: resubmitOffer.name })}</Alert.Description>
          </Alert.Content>
          <Button size="xs" variant="outline" alignSelf="center" onClick={() => { action.reset(); setResubmitting(resubmitOffer); setSavedReturned(null); }}>{t('item.resubmit')}</Button>
          <CloseButton size="sm" aria-label={t('common:actions.close')} onClick={() => setSavedReturned(null)} />
        </Alert.Root>
      )}
      <ItemsTable
        canEditQuantity={(it) => canModifyItem(it, batch, caller)}
        onQuantityChange={saveQuantity}
        items={grouped}
        groupBy={groupBy === 'none' ? undefined : (i) => groupKey(groupBy, i, purchasing)}
        groupLabel={groupBy === 'none' ? undefined : (key, rows) => (
          <HStack gap="2" wrap="wrap">
            <Text fontWeight="semibold">{groupName(key)}</Text>
            <Badge variant="subtle">{t('grouping.itemCount', { count: rows.length })}</Badge>
            <Text textStyle="sm" color="fg.muted">{formatEstimate(rows.filter(countsTowardEstimate), rates, baseCurrency)}</Text>
          </HStack>
        )}
        allItems={items}
        reviewAsIcon={purchasing}
        team={team}
        nameOf={nameOf}
        showRequester={internal}
        selection={{ selected: picked, onChange: setPicked }}
        rowActions={anyActions ? rowActions : undefined}
        empty={
          <Card.Root size="sm">
            <Card.Body>
              {items.length === 0
                ? <EmptyState icon={<LuPackageOpen />} title={t('item.empty')} />
                : <EmptyState icon={<LuSearchX />} title={t('filters.noMatch')} description={t('filters.noMatchHint')} />}
            </Card.Body>
          </Card.Root>
        }
      />
      {visible.length > 0 && <EstimateSummary items={visible.filter(countsTowardEstimate)} rates={rates} hint={t('totals.excludes')} />}

      <SelectionBar count={selected.length} onClear={clearSelection}>
        <Text textStyle="sm" color="fg.muted" fontVariantNumeric="tabular-nums">{selectedEstimate}</Text>
        {internal && batch.status === 'reviewing' && <ReviewBar batch={batch} caller={caller} selected={decidable} onDone={clearSelection} />}
      </SelectionBar>

      <ItemFormModal purposeOptional={canAdmin(caller)} onSaved={(saved) => setQtyError((e) => (e?.item.id === saved.id ? null : e))} open={editing !== null} onClose={() => { setEditing(null); setCopyFrom(null); setRelatedTo(null); }} batch={batch} team={team} defaultSubgroupId={defaultSubgroupId} item={editing && editing !== 'new' ? editing : undefined} resubmittable={editing !== null && editing !== 'new' && showResubmit(editing, batch, caller)} prefill={editing === 'new' ? copyFrom ?? undefined : undefined} relatedTo={editing === 'new' ? relatedTo ?? undefined : undefined} />
      <ResubmitDialog item={resubmitting} loading={action.isPending} error={resubmitting ? action.error : null} onClose={() => setResubmitting(null)}
        onConfirm={(note) => resubmitting && action.mutate({ item: resubmitting, action: 'resubmit', note }, { onSuccess: () => setResubmitting(null) })} />
      <ReasonModal
        open={!!withdrawing}
        title={t('item.withdraw')}
        body={t('item.withdrawConfirm', { name: withdrawing?.name })}
        confirmLabel={t('item.withdraw')}
        danger
        loading={action.isPending}
        error={withdrawing ? action.error : null}
        onClose={() => setWithdrawing(null)}
        onConfirm={() => withdrawing && action.mutate({ item: withdrawing, action: 'withdraw' }, { onSuccess: () => setWithdrawing(null) })}
      />
      <ReasonModal
        open={!!deciding}
        title={deciding?.decision === 'reject' ? t('review.reject') : t('review.return')}
        body={`${t('review.commentHelp', { count: 1 })} ${deciding?.decision === 'reject' ? t('review.rejectNote') : t('review.returnNote')}`}
        reasonLabel={t('review.comment')}
        confirmLabel={deciding?.decision === 'reject' ? t('review.reject') : t('review.return')}
        danger={deciding?.decision === 'reject'}
        loading={review.isPending}
        error={deciding ? review.error : null}
        items={items}
        onClose={() => setDeciding(null)}
        onConfirm={(comment) => deciding && review.mutate({ decisions: [{ itemId: deciding.item.id, decision: deciding.decision, version: deciding.item.version, comment }] }, { onSuccess: () => setDeciding(null) })}
      />
      <ReasonModal
        open={!!deleting}
        title={t('item.delete')}
        body={t('item.deleteConfirm', { name: deleting?.name })}
        confirmLabel={t('item.delete')}
        danger
        loading={remove.isPending}
        error={deleting ? remove.error : null}
        onClose={() => setDeleting(null)}
        onConfirm={() => deleting && remove.mutate(deleting, { onSuccess: () => setDeleting(null) })}
      />
      <ReasonModal
        open={!!forcing}
        title={t('review.forceReject')}
        body={`${t('review.forceHelp', { name: forcing?.name })} ${t('review.forceRejectHint')}`}
        reasonLabel={t('review.reason')}
        confirmLabel={t('review.forceReject')}
        danger
        loading={action.isPending}
        error={forcing ? action.error : null}
        onClose={() => setForcing(null)}
        onConfirm={(reason) => forcing && action.mutate({ item: forcing, action: 'force-reject', reason }, { onSuccess: () => setForcing(null) })}
      />
      <ReasonModal reasonLabel={t('common:undo.reason')}
        open={!!undoing}
        title={undoLabel}
        body={undoing?.what === 'review' ? t('item.undoReviewHelp', { name: undoing.item.name }) : t(undoing?.what === 'external' ? 'item.externalUndoHelp' : 'item.unpurchasableUndoHelp', { name: undoing?.item.name })}
        confirmLabel={undoLabel}
        loading={action.isPending}
        error={undoing ? action.error : null}
        onClose={() => setUndoing(null)}
        onConfirm={(reason) => undoing && action.mutate({ item: undoing.item, action: undoing.what === 'review' ? 'review/undo' : `${undoing.what}/undo`, reason }, { onSuccess: () => setUndoing(null) })}
      />
      <ReasonModal
        open={!!externalizing}
        title={t('item.external')}
        body={t('item.externalHelp', { name: externalizing?.name })}
        reasonLabel={t('item.externalReasonLabel')}
        confirmLabel={t('item.external')}
        loading={action.isPending}
        error={externalizing ? action.error : null}
        onClose={() => setExternalizing(null)}
        onConfirm={(reason) => externalizing && action.mutate({ item: externalizing, action: 'external', reason }, { onSuccess: () => setExternalizing(null) })}
      />
      <ReasonModal
        open={!!unbuyable}
        title={t('item.unpurchasable')}
        body={t('item.unpurchasableHelp', { name: unbuyable?.name })}
        reasonLabel={t('item.unpurchasableReason')}
        confirmLabel={t('item.unpurchasable')}
        danger
        loading={action.isPending}
        error={unbuyable ? action.error : null}
        onClose={() => setUnbuyable(null)}
        onConfirm={(reason) => unbuyable && action.mutate({ item: unbuyable, action: 'unpurchasable', reason }, { onSuccess: () => setUnbuyable(null) })}
      />
    </Stack>
  );
}
