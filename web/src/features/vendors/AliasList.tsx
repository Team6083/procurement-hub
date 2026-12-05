import { Text } from '@chakra-ui/react';
import { Tooltip } from '@team6083/ui';
import { useTranslation } from 'react-i18next';

/** The first `visible` aliases, then "+N more"; hovering (or focusing) shows all of them. */
export function AliasList({ aliases, visible = 2 }: { aliases: string[]; visible?: number }) {
  const { t } = useTranslation('admin');
  if (aliases.length === 0) return <>—</>;
  const shown = aliases.slice(0, visible).join(', ');
  const rest = aliases.length - visible;
  if (rest <= 0) return <Text as="span" overflowWrap="anywhere">{shown}</Text>;
  return (
    <Tooltip content={aliases.join(', ')} openDelay={200} contentProps={{ maxW: 'sm', whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>
      <Text as="span" tabIndex={0} overflowWrap="anywhere">
        {shown}{' '}
        <Text as="span" color="fg.muted">{t('vendors.aliasesMore', { count: rest })}</Text>
      </Text>
    </Tooltip>
  );
}
