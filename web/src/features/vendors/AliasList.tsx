import { HStack, Text } from '@chakra-ui/react';
import { Tooltip } from '@team6083/ui';
import { useTranslation } from 'react-i18next';

/** Shown aliases longer than this (joined) may be cut off by the one-line limit, so they get the tooltip too. */
const LONG = 40;

/**
 * The first `visible` aliases on one line, cut off with an ellipsis when too long, then "+N more"; hovering (or
 * focusing) shows all of them. Keeps a vendor with many or long aliases to a single line.
 */
export function AliasList({ aliases, visible = 2 }: { aliases: string[]; visible?: number }) {
  const { t } = useTranslation('admin');
  if (aliases.length === 0) return <>—</>;
  const shown = aliases.slice(0, visible).join(', ');
  const rest = aliases.length - visible;
  const line = (
    <HStack as="span" gap="1" minW="0" maxW="xs" tabIndex={rest > 0 || shown.length > LONG ? 0 : undefined}>
      <Text as="span" truncate minW="0">{shown}</Text>
      {rest > 0 && <Text as="span" flexShrink="0" color="fg.muted">{t('vendors.aliasesMore', { count: rest })}</Text>}
    </HStack>
  );
  if (rest <= 0 && shown.length <= LONG) return line;
  return (
    <Tooltip content={aliases.join(', ')} openDelay={200} contentProps={{ maxW: 'sm', whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>
      {line}
    </Tooltip>
  );
}
