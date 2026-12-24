import { Button } from '@chakra-ui/react';
import { toaster } from '@team6083/ui';
import { useTranslation } from 'react-i18next';
import { LuLink } from 'react-icons/lu';
import { useMatchVendors } from '../../api/batches';
import { errorMessage } from '../../api/errors';

/** Links the batch's items to vendors added to the list after the items were written, and says what was linked. */
export function MatchVendorsButton({ batchId }: { batchId: string }) {
  const { t } = useTranslation('batches');
  const match = useMatchVendors(batchId);
  const run = () => match.mutate(undefined, {
    onSuccess: ({ linked, unmatchedCount }) => {
      const count = linked.reduce((n, v) => n + v.count, 0);
      const description = [
        linked.map((v) => t('matchVendors.vendor', { name: v.vendorName, count: v.count })).join(', '),
        unmatchedCount > 0 ? t('matchVendors.unmatched', { count: unmatchedCount }) : '',
      ].filter(Boolean).join(' · ');
      if (count > 0) toaster.success({ title: t('matchVendors.linked', { count }), description });
      else toaster.info({ title: t('matchVendors.none'), description });
    },
    onError: (err) => toaster.error({ title: t('matchVendors.failed'), description: errorMessage(t, err) }),
  });
  return (
    <Button size="sm" variant="outline" title={t('matchVendors.hint')} loading={match.isPending} onClick={run}>
      <LuLink />
      {t('matchVendors.button')}
    </Button>
  );
}
