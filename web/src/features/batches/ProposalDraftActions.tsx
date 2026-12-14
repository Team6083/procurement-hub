import { Box, Button, HStack, Stack, Text } from '@chakra-ui/react';
import { Tooltip } from '@team6083/ui';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { LuPencil, LuTrash2 } from 'react-icons/lu';
import { useNavigate } from 'react-router';
import { useDeleteBatch, useSubmitProposal } from '../../api/batches';
import type { Batch } from '../../api/types';
import { ReasonModal } from '../../components/ReasonModal';
import { paths } from '../../paths';

/**
 * The proposer's buttons on their proposal draft: edit it, delete it (confirmed) or submit it as a proposal, the one
 * solid button. `itemCount` is the number of items that count (undefined while loading); a draft needs one to be submitted.
 */
export function ProposalDraftActions({ batch, itemCount, onEdit }: { batch: Batch; itemCount: number | undefined; onEdit: () => void }) {
  const { t } = useTranslation('batches');
  const navigate = useNavigate();
  const [active, setActive] = useState<'submit' | 'delete' | null>(null);
  const submit = useSubmitProposal(batch.id);
  const remove = useDeleteBatch(batch.id);
  const noItems = itemCount === 0;
  const close = () => { setActive(null); submit.reset(); remove.reset(); };

  return (
    <>
      <Stack gap="1" align="flex-end">
        <HStack gap="2" wrap="wrap" justify="flex-end">
          <Button size="sm" variant="outline" onClick={onEdit}>
            <LuPencil />
            {t('edit.button')}
          </Button>
          <Button size="sm" variant="subtle" colorPalette="red" onClick={() => setActive('delete')}>
            <LuTrash2 />
            {t('draft.delete')}
          </Button>
          <Tooltip content={t('draft.noItems')} disabled={!noItems}>
            <Box as="span" display="inline-block" tabIndex={noItems ? 0 : undefined}>
              <Button size="sm" disabled={noItems} onClick={() => setActive('submit')}>{t('draft.submit')}</Button>
            </Box>
          </Tooltip>
        </HStack>
        {noItems && <Text textStyle="sm" color="fg.muted">{t('draft.noItems')}</Text>}
      </Stack>
      {active === 'submit' && (
        <ReasonModal
          open
          title={t('draft.submit')}
          body={t('draft.submitConfirm')}
          confirmLabel={t('draft.submit')}
          loading={submit.isPending}
          error={submit.error}
          onClose={close}
          onConfirm={() => submit.mutate(undefined, { onSuccess: close })}
        />
      )}
      {active === 'delete' && (
        <ReasonModal
          open
          title={t('draft.delete')}
          body={t('draft.deleteConfirm')}
          confirmLabel={t('draft.delete')}
          danger
          loading={remove.isPending}
          error={remove.error}
          onClose={close}
          onConfirm={() => remove.mutate(batch.version, { onSuccess: () => void navigate(paths.batches) })}
        />
      )}
    </>
  );
}
