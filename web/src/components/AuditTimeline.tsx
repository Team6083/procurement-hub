import { Button, HStack, Stack, Text, Timeline } from '@chakra-ui/react';
import { EmptyState } from '@team6083/ui';
import type { UseInfiniteQueryResult, InfiniteData } from '@tanstack/react-query';
import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { LuCircleDot, LuHistory } from 'react-icons/lu';
import type { AuditEvent, Page } from '../api/types';
import { shortDate } from '../features/dates';
import { ErrorAlert } from './ErrorAlert';
import { ListSkeleton } from './PageStates';

/** How one object's events read: the action's title, what changed, and who did it. */
export interface AuditFormat {
  title: (ev: AuditEvent) => string;
  detail?: (ev: AuditEvent) => ReactNode;
  /** The icon in the event's indicator; a generic dot when absent. */
  icon?: (ev: AuditEvent) => ReactNode;
  actor: (actor: string) => string;
  /** How an entry of several events reads (one operation, same action). Without it every event is its own entry. */
  group?: { title: (events: AuditEvent[]) => string; detail: (events: AuditEvent[]) => ReactNode };
}

export const isSystemActor = (actor: string) => actor.startsWith('system:');

/** i18n key for an audit action such as "batch.open" (in the namespace of the object's timeline). */
export const auditActionKey = (action: string) => `timeline.actions.${action.replace(/\./g, '_')}`;

/** Puts the events of one operation with the same action together, at the place of the first one. */
export function groupByOperation(events: AuditEvent[]): AuditEvent[][] {
  const groups = new Map<string, AuditEvent[]>();
  for (const ev of events) {
    const key = ev.operationId ? `${ev.operationId} ${ev.action}` : ev.id;
    const group = groups.get(key);
    if (group) group.push(ev);
    else groups.set(key, [ev]);
  }
  return [...groups.values()];
}

/** The comment all events share, if they do. */
export const sharedComment = (events: AuditEvent[]) => (events.every((e) => e.comment === events[0]?.comment) ? events[0]?.comment : undefined);

/** The timeline of a batch or a vendor order (newest first, as the server sends it), with load more. */
export function AuditTimeline({ audit, format, emptyTitle }: { audit: UseInfiniteQueryResult<InfiniteData<Page<AuditEvent>>>; format: AuditFormat; emptyTitle: string }) {
  const { t } = useTranslation();
  if (audit.isPending) return <ListSkeleton />;
  if (audit.error) return <ErrorAlert error={audit.error} />;
  const events = audit.data?.pages.flatMap((p) => p.items) ?? [];
  if (events.length === 0) return <EmptyState icon={<LuHistory />} title={emptyTitle} />;
  return (
    <Stack gap="4">
      <Timeline.Root size="sm">
        {(format.group ? groupByOperation(events) : events.map((ev) => [ev])).map((group) => {
          const ev = group[0]!;
          const many = group.length > 1 ? format.group : undefined;
          const detail = many ? many.detail(group) : format.detail?.(ev);
          const comment = sharedComment(group);
          return (
            <Timeline.Item key={ev.id}>
              <Timeline.Connector>
                <Timeline.Separator />
                <Timeline.Indicator>{format.icon?.(ev) ?? <LuCircleDot />}</Timeline.Indicator>
              </Timeline.Connector>
              <Timeline.Content>
                <Timeline.Title>{many ? many.title(group) : format.title(ev)}</Timeline.Title>
                {detail && <Text as="div" textStyle="sm" color="fg.muted" overflowWrap="anywhere">{detail}</Text>}
                {comment && <Text textStyle="sm" color="fg.muted" whiteSpace="pre-wrap">“{comment}”</Text>}
                <Timeline.Description>{format.actor(ev.actor)} · {shortDate(ev.at)}</Timeline.Description>
              </Timeline.Content>
            </Timeline.Item>
          );
        })}
      </Timeline.Root>
      {audit.hasNextPage && (
        <HStack>
          <Button size="sm" variant="outline" loading={audit.isFetchingNextPage} onClick={() => void audit.fetchNextPage()}>{t('actions.loadMore')}</Button>
        </HStack>
      )}
    </Stack>
  );
}
