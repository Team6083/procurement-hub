import { Button, HStack, IconButton, Stack, Switch } from '@chakra-ui/react';
import { DataTable, EmptyState, toaster, type DataColumn } from '@team6083/ui';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { LuDownload, LuExternalLink, LuPencil, LuPlus, LuRefreshCw, LuStore } from 'react-icons/lu';
import { useMeta } from '../api/meta';
import { useSyncPartbook, useVendors } from '../api/vendors';
import type { Vendor } from '../api/types';
import { useAccess } from '../auth/useAccess';
import { ErrorAlert } from '../components/ErrorAlert';
import { ListSkeleton } from '../components/PageStates';
import { SectionActions } from '../components/SectionLayout';
import { safeHttpUrl } from '../features/batches/itemForm';
import { AliasList } from '../features/vendors/AliasList';
import { NameConflictsSection } from '../features/vendors/NameConflictsSection';
import { PartbookImportModal } from '../features/vendors/PartbookImportModal';
import { VendorModal } from '../features/vendors/VendorModal';
import { StatusBadge } from '../components/StatusBadge';

/** The shared vendor list: purchasers and system admins edit it (a tab of Purchasing or of Admin). */
export function VendorsPage() {
  const { t } = useTranslation('admin');
  const { canEditVendors: canEdit } = useAccess();
  const [inactive, setInactive] = useState(false);
  const vendors = useVendors(inactive);
  const partbookEnabled = useMeta().data?.partbookEnabled ?? false;
  const sync = useSyncPartbook();
  const [importing, setImporting] = useState(false);
  const [editing, setEditing] = useState<Vendor | 'new' | null>(null);

  const columns: DataColumn<Vendor>[] = [
    {
      key: 'name', header: t('vendors.name'), priority: 'primary',
      cell: (v) => (
        <HStack gap="1">
          {v.name}
          {safeHttpUrl(v.website) && (
            <IconButton asChild variant="ghost" size="2xs" aria-label={t('vendors.openWebsite', { name: v.name })}>
              <a href={safeHttpUrl(v.website)} target="_blank" rel="noopener noreferrer"><LuExternalLink /></a>
            </IconButton>
          )}
        </HStack>
      ),
    },
    { key: 'aliases', header: t('vendors.aliases'), priority: 'secondary', cell: (v) => <AliasList aliases={v.aliases} /> },
    { key: 'currency', header: t('vendors.currency'), cell: (v) => v.defaultCurrency },
    { key: 'status', header: t('vendors.status'), cell: (v) => (
      <HStack gap="1" wrap="wrap">
        {v.active ? <StatusBadge tone="done">{t('vendors.active')}</StatusBadge> : <StatusBadge tone="neutral">{t('vendors.inactive')}</StatusBadge>}
        {v.partbookCompanyId && <StatusBadge tone="active">{t('vendors.partbookBadge')}</StatusBadge>}
      </HStack>
    ) },
  ];

  return (
    <Stack gap="4">
      {canEdit && (
        <SectionActions>
          {partbookEnabled && (
            <Button size="sm" variant="outline" loading={sync.isPending} onClick={() => sync.mutate(undefined, { onSuccess: () => toaster.success({ title: t('vendors.syncScheduled') }) })}>
              <LuRefreshCw />{t('vendors.syncPartbook')}
            </Button>
          )}
          {partbookEnabled && (
            <Button size="sm" variant="outline" onClick={() => setImporting(true)}><LuDownload />{t('vendors.importPartbook')}</Button>
          )}
          <Button size="sm" onClick={() => setEditing('new')}><LuPlus />{t('vendors.create')}</Button>
        </SectionActions>
      )}
      {sync.error && <ErrorAlert error={sync.error} />}
      {canEdit && partbookEnabled && <NameConflictsSection />}
      <Switch.Root size="sm" checked={inactive} onCheckedChange={(e) => setInactive(e.checked)}>
        <Switch.HiddenInput />
        <Switch.Control />
        <Switch.Label>{t('vendors.showInactive')}</Switch.Label>
      </Switch.Root>
      {vendors.isPending && <ListSkeleton />}
      {vendors.error && <ErrorAlert error={vendors.error} />}
      {vendors.data && (
        <DataTable
          aria-label={t('vendors.title')} rows={vendors.data} columns={columns} getRowId={(v) => v.id}
          rowActions={canEdit ? (v) => [{ value: 'edit', icon: <LuPencil />, label: t('common:actions.edit'), onSelect: () => setEditing(v) }] : undefined}
          empty={<EmptyState icon={<LuStore />} title={t('vendors.empty')} />}
        />
      )}
      <PartbookImportModal open={importing} onClose={() => setImporting(false)} />
      <VendorModal open={editing !== null} vendor={editing && editing !== 'new' ? editing : null} onClose={() => setEditing(null)} />
    </Stack>
  );
}
