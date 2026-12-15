import { Box, Flex, HStack, Icon, Link, Text, VisuallyHidden } from '@chakra-ui/react';
import { DataTable, InfoTip, Tooltip, type DataColumn, type DataSort, type DataTableSelection, type RowAction } from '@team6083/ui';
import { ClampedText } from '../../components/ClampedText';
import { InlineEdit } from '../../components/InlineEdit';
import { useMemo, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { LuChevronsUp } from 'react-icons/lu';
import type { Fulfillment, Item, ItemStatus, Team } from '../../api/types';
import { PersonAvatar } from '../../components/PersonAvatar';
import { PriorityBadge } from './PriorityBadge';
import { priorityLabel, type PriorityKey } from '../teams/priority';
import { format } from './decimal';
import { formatMoney } from '../money';
import { lineTotal } from './estimates';
import { safeHttpUrl } from './itemForm';
import { FulfillmentBadge, ItemStatusBadge, ItemStatusIcon } from './StatusBadges';

type SortKey = 'name' | 'priority' | 'requester' | 'subgroup' | 'quantity' | 'lineTotal' | 'vendor' | 'status';

interface Props {
  items: Item[];
  /** Every item of the batch, when `items` is filtered: a related item is looked up here so it shows even if filtered out. */
  allItems?: Item[];
  team: Team | undefined;
  nameOf: (userId: string) => string;
  /** False for viewers who cannot read the team's members: the requester column is left out. */
  showRequester?: boolean;
  /** A row's actions (edit, withdraw, resubmit, force reject...), folded into its ⋯ menu. */
  rowActions?: (item: Item) => RowAction[];
  selection?: DataTableSelection<Item>;
  empty?: ReactNode;
  /** While purchasing runs, the review status is an icon before the name and the status column keeps only the fulfillment. */
  reviewAsIcon?: boolean;
  /** Items whose quantity can be edited in place; needs onQuantityChange. */
  canEditQuantity?: (item: Item) => boolean;
  /**
   * Called with a valid new quantity (a whole number of at least 1) when the user commits an inline edit. The promise settles
   * with the save, after the refetch that follows it: on failure the input shows the server's quantity again.
   */
  onQuantityChange?: (item: Item, quantity: number) => Promise<unknown>;
  /** Splits the rows under group headings, in the order the rows come; the column sort applies within each group. */
  groupBy?: (item: Item) => string;
  groupLabel?: (key: string, items: Item[]) => ReactNode;
}

/** A valid quantity: a whole number of at least 1. */
const WHOLE = /^[1-9]\d*$/;

/**
 * The quantity as an editable number: click or focus it to type; Enter or leaving the field saves, Escape cancels. Input
 * that is not a whole number of at least 1 is flagged while typing and, when committed, gives way to the saved quantity
 * without being sent. While a save and its refetch are in flight it cannot be edited again: a second edit would carry the
 * old If-Match and conflict. An unsaved draft survives refreshes of the row unless the quantity itself changed.
 */
function QuantityInput({ item, onCommit }: { item: Item; onCommit: (q: number) => Promise<unknown> }) {
  const { t } = useTranslation('batches');
  // What the user typed; null shows the server's quantity. A change of that quantity drops the draft.
  const [edit, setEdit] = useState<string | null>(null);
  const [base, setBase] = useState(item.quantity);
  if (base !== item.quantity) {
    setBase(item.quantity);
    setEdit(null);
  }
  const draft = edit ?? String(item.quantity);
  const [busy, setBusy] = useState(false);
  const commit = (typed: string) => {
    const text = typed.trim();
    if (!WHOLE.test(text) || Number(text) === item.quantity) { setEdit(null); return; }
    setBusy(true);
    onCommit(Number(text)).then(() => setBusy(false), () => { setBusy(false); setEdit(null); });
  };
  return (
    <InlineEdit
      ms="auto" value={draft} onValueChange={setEdit} onCommit={commit} onRevert={() => setEdit(null)} busy={busy}
      invalid={!WHOLE.test(draft.trim())} label={`${t('item.quantity')}: #${item.seqNo} ${item.name}`}
      inputProps={{ inputMode: 'numeric', title: t('validation.quantity') }}
      onClick={(e) => e.stopPropagation()}
    />
  );
}

/**
 * A small line under the item's name: the purpose, a review comment or a reason. Keeps the writer's line breaks and stops
 * after two lines; the whole text shows on hover or focus.
 */
function NoteLine({ color, text }: { color: string; text: string }) {
  return <ClampedText text={text} lines={2} textStyle="xs" fontWeight="normal" color={color} whiteSpace="pre-wrap" />;
}

/** The status column sorts in workflow order, not by the translated name: waiting on someone first, then done, then out. */
export const STATUS_ORDER: ItemStatus[] = ['pending', 'returned', 'approved', 'rejected', 'withdrawn'];
/** While purchasing runs the column shows the fulfillment, so it sorts by that: from not ordered to received, then the ones handled elsewhere. */
export const FULFILLMENT_ORDER: Fulfillment[] = ['not_ordered', 'partially_ordered', 'ordered', 'partially_received', 'received', 'closed', 'external', 'unpurchasable'];

const total = (i: Item) => {
  const d = lineTotal(i);
  return Number(d.n) / 10 ** d.s;
};

/** The batch's items: name first, numbers right-aligned, detail columns dropped on narrow screens; sortable by any column. */
export function ItemsTable({ items, allItems = items, team, nameOf, showRequester = true, rowActions, selection, empty, reviewAsIcon = false, canEditQuantity, onQuantityChange, groupBy, groupLabel }: Props) {
  const { t } = useTranslation('batches');
  const subgroupName = (id: string) => team?.subgroups.find((g) => g.id === id)?.name ?? '';
  const seqById = useMemo(() => new Map(allItems.map((i) => [i.id, i.seqNo])), [allItems]);
  const prio = (p: number) => priorityLabel(team?.priorityLabels, String(p) as PriorityKey, (k) => t(`teams:priority.default.${k}`));

  // Like a spreadsheet: the first click sorts ascending, the second descending, the third restores the batch order.
  const [by, setBy] = useState<DataSort['by']>(null);
  // `label` names the column on a phone's card and in the sort menu; `rest.header` may replace what the table header shows.
  const col = (key: SortKey, label: string, sortValue: (i: Item) => string | number | null, rest: Omit<DataColumn<Item>, 'key' | 'header' | 'label' | 'sortValue'> & { header?: ReactNode }): DataColumn<Item> => ({
    key, label, sortValue, ...rest, header: rest.header ?? label,
  });

  const columns: DataColumn<Item>[] = [
    col('name', t('item.name'), (i) => i.name, {
      priority: 'primary',
      cell: (it) => {
        const url = safeHttpUrl(it.productUrl);
        return (
          <Box as="span" display="block" textAlign="start" overflowWrap="anywhere">
            <Flex as="span" align="flex-start" gap="1.5">
              {/* Markers sit in a box one line tall, so they centre on the first line of the name. */}
              {reviewAsIcon && <Box as="span" display="inline-flex" alignItems="center" h="1lh" flexShrink={0}><ItemStatusIcon status={it.status} /></Box>}
              <ClampedText text={`#${it.seqNo} ${it.name}`} flex="0 1 auto" minW="0">
                <Text as="span" color="fg.muted" fontWeight="normal" fontVariantNumeric="tabular-nums" me="1.5">#{it.seqNo}</Text>
                {url ? <Link display="inline" href={url} target="_blank" rel="noopener noreferrer" color="fg" textUnderlineOffset="3px">{it.name}</Link> : it.name}
              </ClampedText>
              {/* A marker that this item has notes; the notes show on click or focus. */}
              {it.notes && (
                <Box as="span" display="inline-flex" alignItems="center" h="1lh" flexShrink={0}>
                  <InfoTip buttonProps={{ 'aria-label': `${t('item.notes')}: #${it.seqNo}` }}>
                    <Text whiteSpace="pre-wrap" overflowWrap="anywhere" maxW="xs">{it.notes}</Text>
                  </InfoTip>
                </Box>
              )}
            </Flex>
            {it.purpose && <NoteLine color="fg.muted" text={it.purpose} />}
            {it.relatedItemId && <NoteLine color="fg.muted" text={t('item.relatedTo', { seq: seqById.get(it.relatedItemId) ?? '?' })} />}
            {it.status === 'returned' && it.review?.comment && <NoteLine color="fg.warning" text={t('item.returnedComment', { comment: it.review.comment })} />}
            {it.resubmitNote && it.status === 'pending' && <NoteLine color="fg.info" text={t('item.resubmitNoteLine', { note: it.resubmitNote })} />}
            {it.status === 'rejected' && it.review?.comment && <NoteLine color="fg.error" text={t('item.rejectedComment', { comment: it.review.comment })} />}
            {it.external?.reason && <NoteLine color="fg.muted" text={t('item.externalReason', { reason: it.external.reason })} />}
            {it.unpurchasable?.reason && <NoteLine color="fg.muted" text={t('item.unpurchasableReason', { reason: it.unpurchasable.reason })} />}
          </Box>
        );
      },
    }),
    // An icon for a header: the word would be far wider than the P1–P5 badges under it.
    col('priority', t('item.priority'), (i) => i.priority, {
      header: (
        <Tooltip content={t('item.priority')}>
          <Box as="span" display="inline-flex"><Icon as={LuChevronsUp} boxSize="4" aria-hidden /><VisuallyHidden>{t('item.priority')}</VisuallyHidden></Box>
        </Tooltip>
      ),
      cell: (it) => <PriorityBadge priority={it.priority} label={prio(it.priority)} />,
    }),
    ...(showRequester ? [col('requester', t('item.requester'), (i) => nameOf(i.requesterId), { cell: (it) => <PersonAvatar name={nameOf(it.requesterId)} /> })] : []),
    col('subgroup', t('item.subgroup'), (i) => subgroupName(i.subgroupId), { cell: (it) => subgroupName(it.subgroupId) || null }),
    col('vendor', t('item.vendor'), (i) => i.vendorName, { priority: 'secondary', cell: (it) => it.vendorName || null }),
    col('quantity', t('item.quantity'), (i) => i.quantity, {
      numeric: true,
      cell: (it) => (onQuantityChange && canEditQuantity?.(it)
        ? <QuantityInput key={it.id} item={it} onCommit={(q) => onQuantityChange(it, q)} />
        : it.quantity),
    }),
    // Unit price under the total: one money column instead of two.
    col('lineTotal', t('item.lineTotal'), total, {
      numeric: true,
      cell: (it) => (
        <Box as="span" display="block">
          <Text as="span" display="block">{formatMoney(format(lineTotal(it)), it.estimatedUnitPrice.currency)}</Text>
          <Text as="span" display="block" textStyle="xs" color="fg.muted">{t('item.each', { price: formatMoney(it.estimatedUnitPrice.amount, it.estimatedUnitPrice.currency) })}</Text>
        </Box>
      ),
    }),
    col('status', t('item.status'), (i) => (reviewAsIcon ? (i.fulfillment ? FULFILLMENT_ORDER.indexOf(i.fulfillment) : null) : STATUS_ORDER.indexOf(i.status)), { cell: (it) => (
      reviewAsIcon
        ? (it.fulfillment ? <FulfillmentBadge value={it.fulfillment} /> : null)
        : (
          <HStack gap="1" wrap="nowrap">
            <ItemStatusBadge status={it.status} />
            {it.fulfillment && <FulfillmentBadge value={it.fulfillment} />}
          </HStack>
        )
    ) }),
  ];

  return (
    <DataTable
      aria-label={t('tabs.items')}
      rows={items}
      sort={{ by, onChange: setBy }}
      columns={columns}
      getRowId={(i) => i.id}
      selection={selection}
      rowActions={rowActions}
      empty={empty}
      emptyCell={'—'}
      groupBy={groupBy}
      groupLabel={groupLabel}
    />
  );
}
