import { Button, Stack, Text } from '@chakra-ui/react';
import { useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { LuBan, LuCheck, LuCircleCheck, LuEye, LuFilePlus, LuLink, LuPencil, LuPlay, LuRotateCcw, LuSend, LuShoppingCart, LuTrash2, LuUsers, LuUndo2, LuX } from 'react-icons/lu';
import { useBatchAudit } from '../../api/batches';
import type { AuditEvent } from '../../api/types';
import { AuditTimeline, auditActionKey, isSystemActor, sharedComment } from '../../components/AuditTimeline';

const actionIcons: Record<string, ReactNode> = {
  'batch.created': <LuFilePlus />, 'batch.proposed': <LuSend />, 'batch.submit_proposal': <LuSend />, 'batch.updated': <LuPencil />, 'batch.assignments_changed': <LuUsers />,
  'batch.open': <LuPlay />, 'batch.start_review': <LuEye />, 'batch.close': <LuCircleCheck />, 'batch.reopen': <LuRotateCcw />,
  'batch.cancel': <LuBan />, 'batch.reject_proposal': <LuX />, 'batch.withdraw_proposal': <LuUndo2 />, 'batch.auto_transition': <LuPlay />,
  'item.created': <LuFilePlus />, 'item.updated': <LuPencil />, 'item.needed_by_changed': <LuPencil />, 'item.withdrawn': <LuUndo2 />, 'item.deleted': <LuTrash2 />, 'item.resubmitted': <LuSend />,
  'item.approved': <LuCheck />, 'item.returned': <LuRotateCcw />, 'item.rejected': <LuX />, 'item.force_rejected': <LuBan />,
  'item.unpurchasable': <LuShoppingCart />, 'item.external': <LuShoppingCart />, 'item.external_undone': <LuUndo2 />, 'item.vendor_matched': <LuLink />,
};

/** `#seqNo name` of the item an `item.deleted` event removed, from its stored snapshot. */
export function deletedItemLabel(ev: AuditEvent): string | null {
  const from = ev.changes?.[0]?.from;
  if (!from || typeof from !== 'object') return null;
  const { seqNo, name } = from as { seqNo?: unknown; name?: unknown };
  const parts = [typeof seqNo === 'number' ? `#${seqNo}` : '', typeof name === 'string' ? name : ''].filter(Boolean);
  return parts.length ? parts.join(' ') : null;
}

/** `#seqNo name` of the item an event is about; null for other events and items deleted since. */
const itemLabel = (ev: AuditEvent) => (ev.item ? `#${ev.item.seqNo} ${ev.item.name}` : null);

const SHOWN_ITEMS = 5;

/** The items of one operation, the first few until expanded; each with its comment unless the entry shows a shared one. */
function EventItems({ events }: { events: AuditEvent[] }) {
  const { t } = useTranslation('batches');
  const [open, setOpen] = useState(false);
  const shared = sharedComment(events) !== undefined;
  return (
    <Stack gap="0.5" align="start">
      {(open ? events : events.slice(0, SHOWN_ITEMS)).map((ev) => (
        <Text key={ev.id} whiteSpace="pre-wrap">
          {itemLabel(ev) ?? t('timeline.deletedItem')}{!shared && ev.comment ? ` “${ev.comment}”` : ''}
        </Text>
      ))}
      {events.length > SHOWN_ITEMS && (
        <Button size="xs" variant="plain" px="0" aria-expanded={open} onClick={() => setOpen(!open)}>
          {open ? t('timeline.showFewer') : t('timeline.showAll', { count: events.length })}
        </Button>
      )}
    </Stack>
  );
}

/** A batch's timeline, its items' events included; people by name. */
export function TimelineTab({ batchId, nameOf }: { batchId: string; nameOf: (id: string) => string }) {
  const { t } = useTranslation('batches');
  const audit = useBatchAudit(batchId);
  const statusChange = (ev: AuditEvent) => {
    if (ev.action === 'item.deleted') return deletedItemLabel(ev);
    if (ev.action === 'item.vendor_matched') return ev.changes?.[0] ? `${String(ev.changes[0].from)} → ${String(ev.changes[0].to)}` : null;
    const c = ev.changes?.find((x) => x.field === 'status');
    if (!c || typeof c.to !== 'string' || !c.to) return null;
    const label = (s: unknown) => (typeof s === 'string' && s ? t(`${ev.objectType === 'item' ? 'itemStatus' : 'status'}.${s}`, { defaultValue: s }) : '');
    return c.from ? `${label(c.from)} → ${label(c.to)}` : label(c.to);
  };
  const actionTitle = (ev: AuditEvent) => t(auditActionKey(ev.action), { defaultValue: t('timeline.generic', { action: ev.action }) });
  return (
    <AuditTimeline
      audit={audit} emptyTitle={t('timeline.empty')}
      format={{
        title: actionTitle,
        detail: (ev) => [itemLabel(ev), statusChange(ev)].filter(Boolean).join(' · '),
        group: {
          title: (evs) => t('timeline.grouped', { title: actionTitle(evs[0]!), count: evs.length }),
          detail: (evs) => (evs[0]!.objectType === 'item' ? <EventItems events={evs} /> : null),
        },
        icon: (ev) => actionIcons[ev.action],
        actor: (a) => (isSystemActor(a) ? t('timeline.system') : nameOf(a)),
      }}
    />
  );
}
