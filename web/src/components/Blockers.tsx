import { List, Text } from '@chakra-ui/react';
import { useTranslation } from 'react-i18next';
import { ApiError } from '@team6083/ui';
import type { Blocker, BlockerSampleItem } from '../api/generated/model';
import { paths } from '../paths';
import { RouteAnchor } from './RouteLinks';

/** The blocker groups carried by a 409 blocked_by_dependency (one per object type); empty for any other error. */
export function blockersOf(error: unknown): Blocker[] {
  if (!(error instanceof ApiError) || error.code !== 'blocked_by_dependency') return [];
  return (Array.isArray(error.details.blockers) ? error.details.blockers : []) as Blocker[];
}

/** The objects that stop an undo (409 blocked_by_dependency, details.blockers: per type a count and the first few objects), each linked when it has a page. */
export function BlockerList({ error }: { error: unknown }) {
  const { t } = useTranslation();
  const blockers = blockersOf(error);
  if (blockers.length === 0) return null;
  const href = (objectType: string, b: BlockerSampleItem) =>
    objectType === 'batch' ? paths.batch(b.id)
      : objectType === 'vendor_order' ? paths.vendorOrder(b.id)
        : b.parentId ? paths.vendorOrder(b.parentId)
          : undefined;
  const kind: Record<string, string> = {
    vendor_order_line: t('undo.blockedLine'), item: t('undo.blockedItem'), batch: t('undo.blockedBatch'), vendor_order: t('undo.blockedVendorOrder'),
    delivery: t('undo.blockedDelivery'), problem: t('undo.blockedProblem'), line_closure: t('undo.blockedClosure'), cost_entry: t('undo.blockedCostEntry'),
  };
  return (
    <div>
      <Text textStyle="sm" fontWeight="medium">{t('undo.blockedTitle')}</Text>
      <List.Root textStyle="sm" ps="4">
        {blockers.flatMap((g) => [
          ...g.sample.map((b) => (
            <List.Item key={`${g.objectType}:${b.id}`}>
              {kind[g.objectType] ?? g.objectType}:{' '}
              {href(g.objectType, b) ? <RouteAnchor to={href(g.objectType, b)!}>{b.label}</RouteAnchor> : b.label}
            </List.Item>
          )),
          ...(g.count > g.sample.length ? [
            <List.Item key={`${g.objectType}:more`}>
              {kind[g.objectType] ?? g.objectType}: {t('undo.blockedMore', { count: g.count - g.sample.length })}
            </List.Item>,
          ] : []),
        ])}
      </List.Root>
    </div>
  );
}
