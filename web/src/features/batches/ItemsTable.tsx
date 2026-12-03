import { Box, Flex, HStack, Input, Link, Text } from '@chakra-ui/react';
import { DataTable, InfoTip, type DataColumn, type DataSort, type DataTableSelection, type RowAction } from '@team6083/ui';
import { ClampedText } from '../../components/ClampedText';
import { useState, type ReactNode } from 'react';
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
   * with the save: on failure the input shows the server's quantity again.
   */
  onQuantityChange?: (item: Item, quantity: number) => Promise<unknown>;
}

/**
 * A quantity input inside the table: Enter or leaving the field saves, Escape reverts; invalid input is flagged and not sent.
 * While a save is in flight, and until the saved version arrives, the input is disabled: a second edit would carry the old
 * If-Match and conflict. An unsaved draft survives refreshes of the row unless the quantity itself changed.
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
  // The version a save was sent from; `done` once the PUT returned. Saving lasts until the row shows a newer version.
  const [saving, setSaving] = useState<{ from: number; done: boolean } | null>(null);
  const busy = !!saving && (!saving.done || item.version === saving.from);
  const valid = /^[1-9]\d*$/.test(draft.trim());
  const commit = () => {
    const q = Number(draft);
    if (busy || !valid || q === item.quantity) return;
    const from = item.version;
    setSaving({ from, done: false });
    onCommit(q).then(
      () => setSaving((s) => (s?.from === from ? { from, done: true } : s)),
      () => { setSaving(null); setEdit(null); },
    );
  };
  return (
    <Input
      size="xs"
      w="5rem"
      ms="auto"
      textAlign="end"
      inputMode="numeric"
      aria-label={`${t('item.quantity')}: #${item.seqNo} ${item.name}`}
      aria-invalid={!valid}
      aria-busy={busy}
      disabled={busy}
      title={valid ? undefined : t('validation.quantity')}
      value={draft}
      onChange={(e) => setEdit(e.target.value)}
      onClick={(e) => e.stopPropagation()}
      onBlur={commit}
      onKeyDown={(e) => {
        if (e.key === 'Enter') { e.preventDefault(); commit(); }
        if (e.key === 'Escape') setEdit(null);
      }}
    />
  );
}

const total = (i: Item) => {
  const d = lineTotal(i);
  return Number(d.n) / 10 ** d.s;
};

/** The batch's items: name first, numbers right-aligned, detail columns dropped on narrow screens; sortable by any column. */
export function ItemsTable({ items, team, nameOf, showRequester = true, rowActions, selection, empty, reviewAsIcon = false, canEditQuantity, onQuantityChange }: Props) {
  const { t } = useTranslation('batches');
  const subgroupName = (id: string) => team?.subgroups.find((g) => g.id === id)?.name ?? '';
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
          <Box as="span" display="block" textAlign="start" overflowWrap="anywhere">
            <Flex as="span" align="flex-start" gap="1.5">
              {/* One line tall, whatever the font size, so the icon centres on the first line of the name. */}
              {reviewAsIcon && <Box as="span" display="inline-flex" alignItems="center" h="1lh" flexShrink={0}><ItemStatusIcon status={it.status} /></Box>}
              <ClampedText text={`#${it.seqNo} ${it.name}`} flex="0 1 auto" minW="0">
                <Text as="span" color="fg.muted" fontWeight="normal" fontVariantNumeric="tabular-nums" me="1.5">#{it.seqNo}</Text>
                {url ? <Link display="inline" href={url} target="_blank" rel="noopener noreferrer" color="fg" textUnderlineOffset="3px">{it.name}</Link> : it.name}
              </ClampedText>
              {/* A marker that this item has notes; the notes show on click or focus. */}
              {it.notes && (
                <Box as="span" display="inline-flex" alignItems="center" h="1lh" flexShrink={0}>
                  <InfoTip buttonProps={{ 'aria-label': `${t('item.notes')}: ${it.notes}` }}>
                    <Text whiteSpace="pre-wrap" overflowWrap="anywhere" maxW="xs">{it.notes}</Text>
                  </InfoTip>
                </Box>
              )}
              {/* The priority and the notes marker ride along with the name instead of taking columns of their own (B3: the
                  table must fit); each is one line tall so it centres on the first line of the name. */}
              <Box as="span" display="inline-flex" alignItems="center" h="1lh" flexShrink={0}>
                <PriorityBadge priority={it.priority} label={prio(it.priority)} />
              </Box>
              
            </Flex>
            {it.purpose && <ClampedText text={it.purpose} lines={2} display="block" textStyle="xs" fontWeight="normal" color="fg.muted" />}
            {it.status === 'returned' && it.review?.comment && (
              <Text textStyle="xs" fontWeight="normal" color="fg.warning">{t('item.returnedComment', { comment: it.review.comment })}</Text>
            )}
            {it.resubmitNote && it.status === 'pending' && (
              <Text textStyle="xs" fontWeight="normal" color="fg.info" whiteSpace="pre-wrap" overflowWrap="anywhere">{t('item.resubmitNoteLine', { note: it.resubmitNote })}</Text>
            )}
            {it.relatedItemId && (
              <Text textStyle="xs" fontWeight="normal" color="fg.muted">{t('item.relatedTo', { seq: items.find((o) => o.id === it.relatedItemId)?.seqNo ?? '?' })}</Text>
            )}
            {it.status === 'rejected' && it.review?.comment && (
              <Text textStyle="xs" fontWeight="normal" color="fg.error">{t('item.rejectedComment', { comment: it.review.comment })}</Text>
            )}
            {it.external?.reason && (
              <Text textStyle="xs" fontWeight="normal" color="fg.muted">{t('item.externalReason', { reason: it.external.reason })}</Text>
            )}
            {it.unpurchasable?.reason && (
              <Text textStyle="xs" fontWeight="normal" color="fg.muted">{t('item.unpurchasableReason', { reason: it.unpurchasable.reason })}</Text>
            )}
          </Box>
        );
      },
    }),
    ...(showRequester ? [col('requester', t('item.requester'), (i) => nameOf(i.requesterId), { cell: (it) => <PersonAvatar name={nameOf(it.requesterId)} /> })] : []),
    col('subgroup', t('item.subgroup'), (i) => subgroupName(i.subgroupId), { cell: (it) => subgroupName(it.subgroupId) || '—' }),
    col('vendor', t('item.vendor'), (i) => i.vendorName, { priority: 'secondary', cell: (it) => it.vendorName || '—' }),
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
    />
  );
}
