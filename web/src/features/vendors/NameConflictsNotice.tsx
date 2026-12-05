import { useState } from 'react';
import { useTranslation } from 'react-i18next';

import { Alert, Button, Dialog, HStack, Stack, Text } from '@chakra-ui/react';
import { LuLink } from 'react-icons/lu';

import type { PartbookNameConflictItem, Vendor } from '../../api/types';
import { usePartbookNameConflicts, useVendors } from '../../api/vendors';
import { ErrorAlert } from '../../components/ErrorAlert';
import { AppDialog, DialogFooter } from '../../components/ui/dialog';
import { useLinkCompany } from './useLinkCompany';

/** One skipped company and the vendor that holds its name; linking it removes it from the list. */
function ConflictRow({ item, vendors }: { item: PartbookNameConflictItem; vendors: Vendor[] | undefined }) {
  const { t } = useTranslation('admin');
  const linker = useLinkCompany(item.id);
  const target = vendors?.find((v) => v.id === item.vendorId);
  return (
    <Stack gap="2" borderWidth="1px" rounded="l2" p="3">
      <HStack justify="space-between" align="start" gap="3" flexWrap="wrap">
        <Stack gap="0" minW="0">
          <Text fontWeight="medium" overflowWrap="anywhere">{item.name}</Text>
          {item.website && <Text fontSize="sm" color="fg.muted" overflowWrap="anywhere">{item.website}</Text>}
          <Text fontSize="sm" color="fg.muted">{t('vendors.nameTaken', { name: item.vendorName })}</Text>
        </Stack>
        <Button size="sm" colorPalette="brand" disabled={!target} loading={linker.isPending} onClick={() => target && linker.link(target)}>
          <LuLink />{t('vendors.linkTo', { name: item.vendorName })}
        </Button>
      </HStack>
      <ErrorAlert error={linker.error} />
    </Stack>
  );
}

function ConflictList({ items }: { items: PartbookNameConflictItem[] }) {
  const vendors = useVendors(true);
  return (
    <>
      <Dialog.Body>
        <Stack gap="3">
          <ErrorAlert error={vendors.error} />
          {items.map((i) => <ConflictRow key={i.id} item={i} vendors={vendors.data} />)}
        </Stack>
      </Dialog.Body>
      <DialogFooter />
    </>
  );
}

/**
 * A one-line notice above the vendor list when the partbook sync skipped companies because a local vendor uses their
 * name; Review opens a dialog to link each one by hand. Renders nothing while there are none.
 */
export function NameConflictsNotice() {
  const { t } = useTranslation('admin');
  const q = usePartbookNameConflicts(true);
  const [open, setOpen] = useState(false);
  if (q.error) return <ErrorAlert error={q.error} />;
  const items = q.data ?? [];
  if (items.length === 0) {
    // Linking the last company closes the dialog; it must not reopen by itself when a later sync skips another.
    if (open) setOpen(false);
    return null;
  }
  return (
    <>
      <Alert.Root status="warning" role="status" alignItems="center">
        <Alert.Indicator />
        <Alert.Content>
          <Alert.Description>{t('vendors.conflictsNotice', { count: items.length })}</Alert.Description>
        </Alert.Content>
        <Button size="xs" variant="outline" onClick={() => setOpen(true)}>{t('vendors.conflictsReview')}</Button>
      </Alert.Root>
      <AppDialog open={open} onClose={() => setOpen(false)} size="lg" title={t('vendors.conflictsTitle')}>
        <ConflictList items={items} />
      </AppDialog>
    </>
  );
}
