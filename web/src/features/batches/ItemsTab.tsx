import { Alert, Badge, Button, Card, CloseButton, Group, HStack, Menu, Portal, Stack, Text } from '@chakra-ui/react';
import { FilterMultiSelect, FilterSelect } from '../../components/FilterSelect';
import { EmptyState, FilterBar, SelectionBar } from '@team6083/ui';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { LuPackageOpen, LuPlus, LuRows3, LuSearchX } from 'react-icons/lu';
import { useDeleteItem, useItemAction, useReview } from '../../api/batches';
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
import { GROUP_BYS, groupKey } from './grouping';
import { countsTowardEstimate } from './filters';
import { itemRowActions, type ItemDialog, type ItemForm } from './itemRowActions';
import { ReviewBar } from './ReviewBar';
import { canAdmin, canAddItem, canModifyItem, canReview, inPurchasing, isMember, showResubmit, type Caller } from './rules';
import { distinct, useItemFilters, withChosen } from './useItemFilters';
import { useItemGrouping } from './useItemGrouping';
import { useQuantitySave } from './useQuantitySave';

/** The menu's radio value for "not grouped" (a radio item needs a string); chooseGroup turns it into null. */
const NOT_GROUPED = 'none';

interface Props {
  batch: Batch;
  team: Team | undefined;
  caller: Caller;
  items: Item[];
  nameOf: (id: string) => string;
  defaultSubgroupId: string;
}

export function ItemsTab({ batch, team, caller, items, nameOf, defaultSubgroupId }: Props) {
  const { t } = useTranslation('batches');
  const internal = isMember(caller) || caller.isSystemAdmin;
  const purchasing = inPurchasing(batch);

  // Which items are shown, and how.
  const { search, setSearch, others, setOther, status, setStatus, statusOptions, activeCount, clearFilters, visible } = useItemFilters(batch, caller, items);
  const { groupBy, chooseGroup, groupName, grouped } = useItemGrouping(visible, { team, nameOf, purchasing, internal });
  const rates = useReferenceRates().data ?? [];
  const baseCurrency = useMeta().data?.baseCurrency ?? '';

  // Selection.
  const [picked, setPicked] = useState<string[]>([]);
  const selected = visible.filter((i) => picked.includes(i.id));
  const selectedEstimate = useEstimateText(selected, rates);
  const decidable = selected.filter((i) => i.status === 'pending');
  const clearSelection = () => setPicked([]);

  // Changes to items.
  const action = useItemAction();
  const remove = useDeleteItem();
  const review = useReview(batch.id);
  const { saveQuantity, error: qtyError, clearError: clearQtyError, resubmitOffer, dismissOffer } = useQuantitySave(batch, caller, items);
  const [form, setForm] = useState<ItemForm | null>(null);
  const [dialog, setDialog] = useState<ItemDialog | null>(null);
  const openDialog = (d: ItemDialog) => {
    if (d.kind === 'delete') remove.reset();
    else if (d.kind === 'decide') review.reset();
    else action.reset();
    setDialog(d);
  };
  /** Closes the dialog only if it is still the one of this kind. */
  const closeDialog = (kind: ItemDialog['kind']) => setDialog((d) => (d?.kind === kind ? null : d));
  const dialogItem = (kind: ItemDialog['kind']) => (dialog?.kind === kind ? dialog.item : null);
  const resubmitting = dialogItem('resubmit');
  const withdrawing = dialogItem('withdraw');
  const deleting = dialogItem('delete');
  const unbuyable = dialogItem('unpurchasable');
  const externalizing = dialogItem('external');
  const forcing = dialogItem('force-reject');
  const deciding = dialog?.kind === 'decide' ? dialog : null;
  const undoing = dialog?.kind === 'undo' ? dialog : null;
  const undoLabel = undoing?.what === 'review' ? t('item.undoReview') : undoing?.what === 'external' ? t('item.externalUndo') : t('item.unpurchasableUndo');

  const approve = (it: Item) => { review.reset(); review.mutate({ decisions: [{ itemId: it.id, decision: 'approve', version: it.version }] }); };
  const rowActions = (it: Item) => itemRowActions(it, { batch, caller, items, t, openDialog, openForm: setForm, approve });
  const anyActions = items.some((i) => rowActions(i).length > 0);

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
                      {groupBy ? t('grouping.buttonSet', { option: t(`item.${groupBy}`) }) : t('grouping.button')}
                    </Button>
                  </Menu.Trigger>
                  {groupBy && <CloseButton size="sm" variant="outline" aria-label={t('grouping.remove')} onClick={() => chooseGroup(null)} />}
                </Group>
                <Portal>
                  <Menu.Positioner>
                    <Menu.Content>
                      <Menu.RadioItemGroup value={groupBy ?? NOT_GROUPED} onValueChange={(e) => chooseGroup(e.value)}>
                        <Menu.RadioItem value={NOT_GROUPED}>
                          {t('grouping.none')}
                          <Menu.ItemIndicator />
                        </Menu.RadioItem>
                        {GROUP_BYS.filter((g) => (g !== 'requester' || internal)).map((g) => (
                          <Menu.RadioItem key={g} value={g}>
                            {t(`item.${g}`)}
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
              <Button size="sm" onClick={() => setForm({})}>
                <LuPlus />
                {t('item.add')}
              </Button>
            )}
          </>
        )}
      >
        <FilterMultiSelect label={t('item.status')} placeholder={t('filters.all')} value={status} onChange={setStatus} options={statusOptions} />
        <FilterSelect label={t('item.subgroup')} value={others.subgroup} onChange={setOther('subgroup')} allLabel={t('filters.all')} options={withChosen(distinct(items.map((i) => i.subgroupId)), others.subgroup).map((id) => ({ value: id, label: team?.subgroups.find((g) => g.id === id)?.name ?? '—' }))} />
        {internal && (
          <FilterSelect label={t('item.requester')} value={others.requester} onChange={setOther('requester')} allLabel={t('filters.all')} options={withChosen(distinct(items.map((i) => i.requesterId)), others.requester).map((id) => ({ value: id, label: nameOf(id) }))} />
        )}
        <FilterSelect label={t('item.priority')} value={others.priority} onChange={setOther('priority')} allLabel={t('filters.all')} options={PRIORITIES.map((p) => ({ value: p, label: `P${p} - ${priorityLabel(team?.priorityLabels, p, (k) => t(`teams:priority.default.${k}`))}` }))} />
        <FilterSelect label={t('item.vendor')} value={others.vendor} onChange={setOther('vendor')} allLabel={t('filters.all')} options={withChosen(distinct(items.map((i) => i.vendorName)), others.vendor).map((o) => ({ value: o, label: o }))} />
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
          <Button size="xs" variant="outline" alignSelf="center" onClick={() => { openDialog({ kind: 'resubmit', item: resubmitOffer }); dismissOffer(); }}>{t('item.resubmit')}</Button>
          <CloseButton size="sm" aria-label={t('common:actions.close')} onClick={dismissOffer} />
        </Alert.Root>
      )}
      <ItemsTable
        canEditQuantity={(it) => canModifyItem(it, batch, caller)}
        onQuantityChange={saveQuantity}
        items={grouped}
        groupBy={groupBy ? (i) => groupKey(groupBy, i, purchasing) : undefined}
        groupLabel={groupBy ? (key, rows) => (
          <HStack gap="2" wrap="wrap">
            <Text fontWeight="semibold">{groupName(key)}</Text>
            <Badge variant="subtle">{t('grouping.itemCount', { count: rows.length })}</Badge>
            <Text textStyle="sm" color="fg.muted">{formatEstimate(rows.filter(countsTowardEstimate), rates, baseCurrency)}</Text>
          </HStack>
        ) : undefined}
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

      <ItemFormModal purposeOptional={canAdmin(caller)} onSaved={(saved) => clearQtyError(saved.id)} open={form !== null} onClose={() => setForm(null)} batch={batch} team={team} defaultSubgroupId={defaultSubgroupId} item={form?.item} resubmittable={!!form?.item && showResubmit(form.item, batch, caller)} prefill={form?.copyFrom} relatedTo={form?.relatedTo} />
      <ResubmitDialog item={resubmitting} loading={action.isPending} error={resubmitting ? action.error : null} onClose={() => closeDialog('resubmit')}
        onConfirm={(note) => resubmitting && action.mutate({ item: resubmitting, action: 'resubmit', note }, { onSuccess: () => closeDialog('resubmit') })} />
      <ReasonModal
        open={!!withdrawing}
        title={t('item.withdraw')}
        body={t('item.withdrawConfirm', { name: withdrawing?.name })}
        confirmLabel={t('item.withdraw')}
        danger
        loading={action.isPending}
        error={withdrawing ? action.error : null}
        onClose={() => closeDialog('withdraw')}
        onConfirm={() => withdrawing && action.mutate({ item: withdrawing, action: 'withdraw' }, { onSuccess: () => closeDialog('withdraw') })}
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
        onClose={() => closeDialog('decide')}
        onConfirm={(comment) => deciding && review.mutate({ decisions: [{ itemId: deciding.item.id, decision: deciding.decision, version: deciding.item.version, comment }] }, { onSuccess: () => closeDialog('decide') })}
      />
      <ReasonModal
        open={!!deleting}
        title={t('item.delete')}
        body={t('item.deleteConfirm', { name: deleting?.name })}
        confirmLabel={t('item.delete')}
        danger
        loading={remove.isPending}
        error={deleting ? remove.error : null}
        onClose={() => closeDialog('delete')}
        onConfirm={() => deleting && remove.mutate(deleting, { onSuccess: () => closeDialog('delete') })}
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
        onClose={() => closeDialog('force-reject')}
        onConfirm={(reason) => forcing && action.mutate({ item: forcing, action: 'force-reject', reason }, { onSuccess: () => closeDialog('force-reject') })}
      />
      <ReasonModal reasonLabel={t('common:undo.reason')}
        open={!!undoing}
        title={undoLabel}
        body={undoing?.what === 'review' ? t('item.undoReviewHelp', { name: undoing.item.name }) : t(undoing?.what === 'external' ? 'item.externalUndoHelp' : 'item.unpurchasableUndoHelp', { name: undoing?.item.name })}
        confirmLabel={undoLabel}
        loading={action.isPending}
        error={undoing ? action.error : null}
        onClose={() => closeDialog('undo')}
        onConfirm={(reason) => undoing && action.mutate({ item: undoing.item, action: undoing.what === 'review' ? 'review/undo' : `${undoing.what}/undo`, reason }, { onSuccess: () => closeDialog('undo') })}
      />
      <ReasonModal
        open={!!externalizing}
        title={t('item.external')}
        body={t('item.externalHelp', { name: externalizing?.name })}
        reasonLabel={t('item.externalReasonLabel')}
        confirmLabel={t('item.external')}
        loading={action.isPending}
        error={externalizing ? action.error : null}
        onClose={() => closeDialog('external')}
        onConfirm={(reason) => externalizing && action.mutate({ item: externalizing, action: 'external', reason }, { onSuccess: () => closeDialog('external') })}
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
        onClose={() => closeDialog('unpurchasable')}
        onConfirm={(reason) => unbuyable && action.mutate({ item: unbuyable, action: 'unpurchasable', reason }, { onSuccess: () => closeDialog('unpurchasable') })}
      />
    </Stack>
  );
}
