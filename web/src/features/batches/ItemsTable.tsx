import { Box, Flex, Grid, HStack, Link, Text } from '@chakra-ui/react';
import { DataTable, InfoTip, type DataColumn, type DataSort, type DataTableSelection, type RowAction } from '@team6083/ui';
import { ClampedText } from '../../components/ClampedText';
import { InlineEdit } from '../../components/InlineEdit';
import { useMemo, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import type { Item, Team } from '../../api/types';
import { PersonAvatar } from '../../components/PersonAvatar';
import { PriorityBadge } from './PriorityBadge';
import { priorityLabel, type PriorityKey } from '../teams/priority';
import { format } from './decimal';
import { formatMoney } from '../money';
import { lineTotal } from './estimates';
import { safeHttpUrl } from './itemForm';
import { FulfillmentBadge, ItemStatusBadge, ItemStatusIcon } from './StatusBadges';

type SortKey = 'name' | 'requester' | 'subgroup' | 'quantity' | 'lineTotal' | 'vendor' | 'status';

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

/** A small line under the item's name: a purpose-like detail, a review comment or a reason. Keeps the writer's line breaks. */
function NoteLine({ color, children }: { color: string; children: ReactNode }) {
  return <Text as="span" display="block" textStyle="xs" fontWeight="normal" color={color} whiteSpace="pre-wrap">{children}</Text>;
}

const total = (i: Item) => {
  const d = lineTotal(i);
  return Number(d.n) / 10 ** d.s;
};

/** The batch's items: name first, numbers right-aligned, detail columns dropped on narrow screens; sortable by any column. */
export function ItemsTable({ items, allItems = items, team, nameOf, showRequester = true, rowActions, selection, empty, reviewAsIcon = false, canEditQuantity, onQuantityChange }: Props) {
  const { t } = useTranslation('batches');
  const subgroupName = (id: string) => team?.subgroups.find((g) => g.id === id)?.name ?? '';
  const seqById = useMemo(() => new Map(allItems.map((i) => [i.id, i.seqNo])), [allItems]);
  const prio = (p: number) => priorityLabel(team?.priorityLabels, String(p) as PriorityKey, (k) => t(`teams:priority.default.${k}`));

  // Like a spreadsheet: the first click sorts ascending, the second descending, the third restores the batch order.
  const [by, setBy] = useState<DataSort['by']>(null);
  const col = (key: SortKey, label: string, sortValue: (i: Item) => string | number, rest: Omit<DataColumn<Item>, 'key' | 'header' | 'label' | 'sortValue'>): DataColumn<Item> => ({
    key, header: label, sortValue, ...rest,
  });

  const columns: DataColumn<Item>[] = [
    col('name', t('item.name'), (i) => i.name, {
      priority: 'primary',
      cell: (it) => {
        const url = safeHttpUrl(it.productUrl);
        return (
          // A grid of the name, the notes marker with the priority, and the lines under the name. In the table the marker and the
          // priority sit at the right, centred in the cell like the other columns' badges and avatar, so they line up across the
          // row however many lines the name has. On a phone's card nothing sits beside the name: they follow its first line.
          <Grid
            as="span"
            textAlign="start"
            columnGap={{ base: '1.5', md: '3' }}
            alignItems="start"
            gridTemplateColumns={{ base: 'minmax(0, max-content) auto', md: 'minmax(0, 1fr) auto' }}
          >
            <Flex as="span" align="flex-start" gap="1.5" gridColumn="1" gridRow="1" minW="0">
              {/* One line tall, so the status icon centres on the first line of the name. */}
              {reviewAsIcon && <Box as="span" display="inline-flex" alignItems="center" h="1lh" flexShrink={0}><ItemStatusIcon status={it.status} /></Box>}
              <ClampedText text={`#${it.seqNo} ${it.name}`} flex="0 1 auto" minW="0">
                <Text as="span" color="fg.muted" fontWeight="normal" fontVariantNumeric="tabular-nums" me="1.5">#{it.seqNo}</Text>
                {url ? <Link display="inline" href={url} target="_blank" rel="noopener noreferrer" color="fg" textUnderlineOffset="3px">{it.name}</Link> : it.name}
              </ClampedText>
            </Flex>
            <HStack as="span" gap="1.5" gridColumn="2" gridRow={{ base: '1', md: '1 / span 2' }} alignSelf={{ base: 'start', md: 'center' }} h={{ base: '1lh', md: 'auto' }}>
              {/* A marker that this item has notes; the notes show on click or focus. */}
              {it.notes && (
                <InfoTip buttonProps={{ 'aria-label': `${t('item.notes')}: #${it.seqNo}` }}>
                  <Text whiteSpace="pre-wrap" overflowWrap="anywhere" maxW="xs">{it.notes}</Text>
                </InfoTip>
              )}
              <PriorityBadge priority={it.priority} label={prio(it.priority)} />
            </HStack>
            <Box as="span" display="block" gridColumn={{ base: '1 / -1', md: '1' }} gridRow="2" minW="0" overflowWrap="anywhere">
              {it.purpose && <ClampedText text={it.purpose} lines={2} display="block" textStyle="xs" fontWeight="normal" color="fg.muted" />}
              {it.relatedItemId && <NoteLine color="fg.muted">{t('item.relatedTo', { seq: seqById.get(it.relatedItemId) ?? '?' })}</NoteLine>}
              {it.status === 'returned' && it.review?.comment && <NoteLine color="fg.warning">{t('item.returnedComment', { comment: it.review.comment })}</NoteLine>}
              {it.resubmitNote && it.status === 'pending' && <NoteLine color="fg.info">{t('item.resubmitNoteLine', { note: it.resubmitNote })}</NoteLine>}
              {it.status === 'rejected' && it.review?.comment && <NoteLine color="fg.error">{t('item.rejectedComment', { comment: it.review.comment })}</NoteLine>}
              {it.external?.reason && <NoteLine color="fg.muted">{t('item.externalReason', { reason: it.external.reason })}</NoteLine>}
              {it.unpurchasable?.reason && <NoteLine color="fg.muted">{t('item.unpurchasableReason', { reason: it.unpurchasable.reason })}</NoteLine>}
            </Box>
          </Grid>
        );
      },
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
    col('status', t('item.status'), (i) => t(`itemStatus.${i.status}`, { defaultValue: i.status }), { cell: (it) => (
      reviewAsIcon
        ? (it.fulfillment ? <FulfillmentBadge value={it.fulfillment} /> : '—')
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
    />
  );
}
