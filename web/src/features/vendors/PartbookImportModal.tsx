import { Box, Button, Dialog, HStack, Input, Stack, Text } from '@chakra-ui/react';
import { EmptyState, toaster } from '@team6083/ui';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { LuStore } from 'react-icons/lu';
import { useImportFromPartbook, usePartbookSuppliers, usePutVendor, useVendors } from '../../api/vendors';
import type { PartbookSupplier, Vendor } from '../../api/types';
import { ErrorAlert } from '../../components/ErrorAlert';
import { ListSkeleton } from '../../components/PageStates';
import { StatusBadge } from '../../components/StatusBadge';
import { AppDialog, DialogFooter } from '../../components/ui/dialog';
import { useDebouncedValue } from '../../hooks/useDebouncedValue';

/** One company: linked (badge), a name clash (link to that vendor) or importable. Each row owns its mutations. */
function SupplierRow({ company, vendors }: { company: PartbookSupplier; vendors: Vendor[] | undefined }) {
  const { t } = useTranslation('admin');
  const importer = useImportFromPartbook();
  const put = usePutVendor();
  const conflict = company.nameConflict;
  const target = conflict ? vendors?.find((v) => v.id === conflict.vendorId) : undefined;
  const error = importer.error ?? put.error;

  const link = (vendor: Vendor) =>
    put.mutate({
      vendor,
      body: {
        name: vendor.name, aliases: vendor.aliases, defaultCurrency: vendor.defaultCurrency, website: vendor.website,
        notes: vendor.notes, active: vendor.active, partbookCompanyId: company.id,
      },
    }, { onSuccess: () => toaster.success({ title: t('vendors.linkedToast') }) });

  return (
    <Stack gap="2" borderWidth="1px" rounded="l2" p="3">
      <HStack justify="space-between" align="start" gap="3">
        <Box minW="0">
          <Text fontWeight="medium" overflowWrap="anywhere">{company.name}</Text>
          {company.website && <Text fontSize="sm" color="fg.muted" overflowWrap="anywhere">{company.website}</Text>}
          {!company.vendorId && conflict && <Text fontSize="sm" color="fg.muted">{t('vendors.nameTaken', { name: conflict.vendorName })}</Text>}
        </Box>
        {company.vendorId ? (
          <StatusBadge tone="done">{t('vendors.linked')}</StatusBadge>
        ) : conflict ? (
          <Button size="sm" variant="outline" disabled={!target} loading={put.isPending} onClick={() => target && link(target)}>
            {t('vendors.linkTo', { name: conflict.vendorName })}
          </Button>
        ) : (
          <Button size="sm" variant="outline" loading={importer.isPending} onClick={() => importer.mutate(company.id, { onSuccess: () => toaster.success({ title: t('vendors.imported') }) })}>
            {t('vendors.importAction')}
          </Button>
        )}
      </HStack>
      <ErrorAlert error={error} />
    </Stack>
  );
}

function Inner() {
  const { t } = useTranslation('admin');
  const [search, setSearch] = useState('');
  const q = useDebouncedValue(search.trim(), 300);
  const list = usePartbookSuppliers(q);
  const vendors = useVendors(true);
  const companies = list.data?.pages.flatMap((p) => p.items) ?? [];
  return (
    <>
      <Dialog.Body>
        <Stack gap="3">
          <Input aria-label={t('vendors.importSearch')} placeholder={t('vendors.importSearch')} value={search} onChange={(e) => setSearch(e.target.value)} />
          {list.isPending && <ListSkeleton />}
          {list.error && <ErrorAlert error={list.error} />}
          {list.data && companies.length === 0 && <EmptyState icon={<LuStore />} title={t('vendors.importEmpty')} />}
          {companies.map((c) => <SupplierRow key={c.id} company={c} vendors={vendors.data} />)}
          {list.hasNextPage && (
            <HStack>
              <Button size="sm" variant="outline" loading={list.isFetchingNextPage} onClick={() => void list.fetchNextPage()}>{t('common:actions.loadMore')}</Button>
            </HStack>
          )}
        </Stack>
      </Dialog.Body>
      <DialogFooter />
    </>
  );
}

/** Search partbook's supplier companies and import one as a vendor, or link it to the local vendor with the same name. */
export function PartbookImportModal({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { t } = useTranslation('admin');
  return (
    <AppDialog open={open} onClose={onClose} size="lg" title={t('vendors.importTitle')}>
      <Inner />
    </AppDialog>
  );
}
