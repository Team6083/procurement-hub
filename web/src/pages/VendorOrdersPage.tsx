import { orderLabel } from '../features/labels';
import { Badge, Button, HStack, Stack, Switch } from '@chakra-ui/react';
import { PersonAvatar } from '../components/PersonAvatar';
import { DataTable, EmptyState, FilterBar, type DataColumn } from '@team6083/ui';
import { useEffect, useState } from 'react';
import { useSearchParams } from 'react-router';
import { useTranslation } from 'react-i18next';
import { LuShoppingCart } from 'react-icons/lu';
import { useTeams } from '../api/teams';
import type { VendorOrderSummary } from '../api/types';
import { useVendorOrderList, type OrderFilters } from '../api/vendorOrders';
import { useVendors } from '../api/vendors';
import { FilterSelect } from '../components/FilterSelect';
import { ErrorAlert } from '../components/ErrorAlert';
import { ListSkeleton } from '../components/PageStates';
import { RouteAnchor } from '../components/RouteLinks';
import { useBaseCurrency } from '../api/meta';
import { shortDate } from '../features/dates';
import { formatMoney } from '../features/money';
import { isEndedOrder } from '../features/orders/ended';
import { OrderProgressBadges, OrderStatusBadge, ProvisionalTip } from '../features/orders/StatusBadges';
import { paths } from '../paths';

/** Vendor orders the caller can see; regular users only reach the ones holding their team's lines. */
export function VendorOrdersPage() {
  const { t, i18n } = useTranslation('purchasing');
  const baseCurrency = useBaseCurrency();
  const [params] = useSearchParams();
  const [filters, setFilters] = useState<OrderFilters>(() => ({ status: params.get('status') || undefined, ownerId: params.get('ownerId') || undefined }));
  const [search, setSearch] = useState('');
  const list = useVendorOrderList({ ...filters, q: search });
  const vendors = useVendors(true).data ?? [];
  const teams = useTeams().data ?? [];
  const [showEnded, setShowEnded] = useState(false);
  const loaded = list.data?.pages.flatMap((p) => p.items) ?? [];
  // A status filter or the completed progress filter may target ended orders, so hiding applies only without them.
  const hideEnded = !showEnded && !filters.status && filters.completed !== 'true';
  const rows = hideEnded ? loaded.filter((o) => !isEndedOrder(o)) : loaded;
  const { hasNextPage, isFetchingNextPage, fetchNextPage } = list;
  const fetchFailed = !!list.error;
  // Everything loaded so far is hidden but more exists: fetch on so the empty state is not wrong.
  useEffect(() => {
    if (list.data && rows.length === 0 && hasNextPage && !isFetchingNextPage && !fetchFailed) void fetchNextPage();
  }, [list.data, rows.length, hasNextPage, isFetchingNextPage, fetchFailed, fetchNextPage]);
  const set = (k: keyof OrderFilters) => (v: string) => setFilters({ ...filters, [k]: v || undefined });
  const activeCount = [filters.status, filters.vendorId, filters.teamId, filters.ownerId, filters.completed, filters.receivingState, filters.accountingState].filter(Boolean).length + (showEnded ? 1 : 0);

  const columns: DataColumn<VendorOrderSummary>[] = [
    { key: 'no', header: t('list.number'), priority: 'primary', cell: (o) => <RouteAnchor to={paths.vendorOrder(o.id)}>{orderLabel(o.number)}</RouteAnchor> },
    { key: 'vendor', header: t('list.vendor'), cell: (o) => o.vendorName },
    { key: 'status', header: t('line.status'), cell: (o) => <HStack gap="2"><OrderStatusBadge status={o.status} />{o.provisional && <ProvisionalTip />}</HStack> },
    { key: 'progress', header: t('progress.title'), cell: (o) => <HStack gap="2" wrap="wrap"><OrderProgressBadges order={o} /></HStack> },
    { key: 'owners', header: t('list.owners'), priority: 'secondary', cell: (o) => (o.owners.length === 0 ? '—' : (
      <HStack gap="1">{o.owners.map((x) => <PersonAvatar key={x.id} name={x.displayName} />)}</HStack>
    )) },
    { key: 'ext', header: t('details.externalNo'), priority: 'secondary', cell: (o) => o.externalOrderNo || '—' },
    { key: 'teams', header: t('list.teams'), priority: 'secondary', cell: (o) => o.teamIds.map((id) => teams.find((x) => x.id === id)?.name ?? t('common:unknownTeam')).join(', ') },
    { key: 'lines', header: t('list.lines'), numeric: true, cell: (o) => (o.restricted ? <Badge variant="outline">{t('list.visibleLines', { count: o.lineCount })}</Badge> : o.lineCount) },
    { key: 'net', header: t('breakdown.net'), numeric: true, cell: (o) => (o.restricted ? '—' : formatMoney(o.netBase, baseCurrency, i18n.language)) },
    { key: 'placed', header: t('details.placedAt'), priority: 'secondary', cell: (o) => shortDate(o.placedAt) },
  ];

  return (
    <Stack gap="4">
      <FilterBar
        mb="0" search={{ value: search, onChange: setSearch, placeholder: t('list.search') }} activeCount={activeCount} onClear={() => { setFilters({}); setShowEnded(false); }}
      >
        <FilterSelect label={t('line.status')} value={filters.status} onChange={set('status')} allLabel={t('list.all')} options={['draft', 'placed', 'cancelled'].map((s) => ({ value: s, label: t(`orderStatus.${s}`) }))} />
        <FilterSelect label={t('progress.title')} value={filters.completed} onChange={set('completed')} allLabel={t('list.all')} options={[{ value: 'false', label: t('progress.notCompleted') }, { value: 'true', label: t('progress.completed') }]} />
        <FilterSelect label={t('progress.receiving')} value={filters.receivingState} onChange={set('receivingState')} allLabel={t('list.all')} options={['none', 'partial', 'closed'].map((s) => ({ value: s, label: t(`progress.receivingState.${s}`) }))} />
        <FilterSelect label={t('progress.accounting')} value={filters.accountingState} onChange={set('accountingState')} allLabel={t('list.all')} options={['incomplete', 'provisional', 'final'].map((s) => ({ value: s, label: t(`progress.accountingState.${s}`) }))} />
        <FilterSelect label={t('list.vendor')} value={filters.vendorId} onChange={set('vendorId')} allLabel={t('list.all')} options={vendors.map((v) => ({ value: v.id, label: v.name }))} />
        <FilterSelect label={t('line.team')} value={filters.teamId} onChange={set('teamId')} allLabel={t('list.all')} options={teams.map((x) => ({ value: x.id, label: x.name }))} />
        <FilterSelect label={t('list.owner')} value={filters.ownerId} onChange={set('ownerId')} allLabel={t('list.all')} options={[{ value: 'me', label: t('list.ownerMine') }]} />
        <Switch.Root size="sm" checked={showEnded} onCheckedChange={(e) => setShowEnded(e.checked)}>
          <Switch.HiddenInput />
          <Switch.Control />
          <Switch.Label>{t('list.showEnded')}</Switch.Label>
        </Switch.Root>
      </FilterBar>
      {list.isPending && <ListSkeleton />}
      {list.error && <ErrorAlert error={list.error} />}
      {list.data && (
        <DataTable
          aria-label={t('list.title')} rows={rows} columns={columns} getRowId={(o) => o.id}
          empty={<EmptyState icon={<LuShoppingCart />} title={t('list.empty')} />}
        />
      )}
      {list.hasNextPage && (
        <HStack><Button size="sm" variant="outline" loading={list.isFetchingNextPage} onClick={() => void list.fetchNextPage()}>{t('list.loadMore')}</Button></HStack>
      )}
    </Stack>
  );
}
