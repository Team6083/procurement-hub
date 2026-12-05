import { Badge, Button, HStack, Stack, Text } from '@chakra-ui/react';
import { TitleBar } from '@team6083/ui';
import { useTranslation } from 'react-i18next';
import type { PartbookNameConflictItem } from '../../api/types';
import { usePartbookNameConflicts, useVendors } from '../../api/vendors';
import { ErrorAlert } from '../../components/ErrorAlert';
import { ListSkeleton } from '../../components/PageStates';
import { useLinkCompany } from './useLinkCompany';

function ConflictRow({ item }: { item: PartbookNameConflictItem }) {
  const { t } = useTranslation('admin');
  const vendors = useVendors(true);
  const linker = useLinkCompany(item.id);
  const target = vendors.data?.find((v) => v.id === item.vendorId);
  return (
    <Stack gap="2" borderWidth="1px" rounded="l2" p="3">
      <HStack justify="space-between" align="start" gap="3">
        <Stack gap="0" minW="0">
          <Text fontWeight="medium" overflowWrap="anywhere">{item.name}</Text>
          {item.website && <Text fontSize="sm" color="fg.muted" overflowWrap="anywhere">{item.website}</Text>}
          <Text fontSize="sm" color="fg.muted">{t('vendors.nameTaken', { name: item.vendorName })}</Text>
        </Stack>
        <Button size="sm" variant="outline" disabled={!target} loading={linker.isPending} onClick={() => target && linker.link(target)}>
          {t('vendors.linkTo', { name: item.vendorName })}
        </Button>
      </HStack>
      <ErrorAlert error={linker.error} />
    </Stack>
  );
}

/** Partbook companies the sync skipped because a local vendor uses their name; link them by hand. Hidden when there are none. */
export function NameConflictsSection() {
  const { t } = useTranslation('admin');
  const q = usePartbookNameConflicts(true);
  if (q.data?.length === 0) return null;
  return (
    <Stack gap="2">
      <TitleBar level={2} title={t('vendors.conflictsTitle')} after={q.data ? <Badge>{q.data.length}</Badge> : undefined} description={q.data ? t('vendors.conflictsBody', { count: q.data.length }) : undefined} />
      {q.isPending && <ListSkeleton rows={2} />}
      <ErrorAlert error={q.error} />
      {q.data?.map((i) => <ConflictRow key={i.id} item={i} />)}
    </Stack>
  );
}
