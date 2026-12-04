import { Alert, Button, Card, HStack, Input, SimpleGrid, Stack } from '@chakra-ui/react';
import { TitleBar } from '@team6083/ui';
import { useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { LuPlus, LuSave, LuTrash2 } from 'react-icons/lu';
import { useNavigate } from 'react-router';
import { useCreateDelivery } from '../api/deliveries';
import { ErrorAlert } from '../components/ErrorAlert';
import { FormField } from '../components/ui/field';
import { todayLocal } from '../features/dates';
import { allocate, parseCount } from '../features/receiving/allocate';
import { BoxLineCard, emptyLine, lineErrors, type BoxLineDraft } from '../features/receiving/BoxLineCard';
import { RoleGuard } from '../components/PageStates';
import { useAccess } from '../auth/useAccess';
import { useMe } from '../api/me';
import { clearDraft, loadDraft, useDraftAutosave } from '../features/receiving/deliveryDraft';
import { paths } from '../paths';

function NewDelivery({ userId }: { userId: string }) {
  const { t } = useTranslation('receiving');
  const navigate = useNavigate();
  // The draft left from an earlier visit, read once; restored lines get keys r0, r1, … so new ones (l1, …) never clash.
  const [restored] = useState(() => loadDraft(userId, (i) => `r${i}`));
  const [showRestored, setShowRestored] = useState(restored !== null);
  const seq = useRef(1);
  const [receivedAt, setReceivedAt] = useState(() => restored?.receivedAt ?? todayLocal());
  const [source, setSource] = useState(restored?.source ?? '');
  const [note, setNote] = useState(restored?.note ?? '');
  const [lines, setLines] = useState<BoxLineDraft[]>(() => restored?.lines ?? [emptyLine('l0')]);
  const [showErrors, setShowErrors] = useState(false);
  const draft = useMemo(() => ({ receivedAt, source, note, lines }), [receivedAt, source, note, lines]);
  const autosave = useDraftAutosave(userId, draft);
  // The draft is dropped on the mutation, not in mutate's callback, which does not run once the page is left
  // (a saved box must not come back as a draft); only the redirect depends on still being on the page.
  const create = useCreateDelivery(() => autosave.stop());

  // Functional updates: several lines may drop stale matches in the same render.
  const update = (i: number) => (l: BoxLineDraft) => setLines((prev) => prev.map((x, j) => (j === i ? l : x)));
  const add = () => setLines([...lines, emptyLine(`l${seq.current++}`)]);
  const discard = () => {
    clearDraft(userId);
    setReceivedAt(todayLocal());
    setSource('');
    setNote('');
    setLines([emptyLine(`l${seq.current++}`)]);
    setShowErrors(false);
    setShowRestored(false);
  };
  const invalid = lines.some((l) => Object.values(lineErrors(l)).some(Boolean));

  const save = () => {
    setShowErrors(true);
    if (invalid) return;
    create.mutate(
      {
        receivedAt: receivedAt || undefined,
        source: source.trim(),
        note: note.trim(),
        lines: lines.map((l) => {
          const good = parseCount(l.good) ?? 0;
          const problem = parseCount(l.problem) ?? 0;
          const { matches } = allocate(l.chosen, good, problem);
          return {
            sku: l.sku.trim(), name: l.name.trim(), goodQuantity: good, problemQuantity: problem,
            problemType: problem > 0 ? l.problemType : '', problemNote: problem > 0 ? l.problemNote.trim() : '',
            ...(matches.length > 0 ? { matches } : {}),
          };
        }),
      },
      { onSuccess: (d) => void navigate(paths.delivery(d.id)) },
    );
  };

  return (
    <Stack gap="4">
      <TitleBar level={1} title={t('box.title')} description={t('box.intro')} />
      {showRestored && (
        <Alert.Root status="info" size="sm" alignItems="center">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Title>{t('draft.restored')}</Alert.Title>
            <Alert.Description>{t('draft.restoredHelp')}</Alert.Description>
          </Alert.Content>
          <Button size="xs" variant="outline" onClick={discard}><LuTrash2 />{t('draft.discard')}</Button>
        </Alert.Root>
      )}
      <Card.Root size="sm">
        <Card.Body>
          <SimpleGrid columns={{ base: 1, md: 3 }} gap="3">
            <FormField label={t('box.receivedAt')}>
              <Input type="date" value={receivedAt} onChange={(e) => setReceivedAt(e.currentTarget.value)} />
            </FormField>
            <FormField label={t('box.source')} helperText={t('box.sourceHelp')}>
              <Input value={source} onChange={(e) => setSource(e.currentTarget.value)} />
            </FormField>
            <FormField label={t('box.note')}>
              <Input value={note} onChange={(e) => setNote(e.currentTarget.value)} />
            </FormField>
          </SimpleGrid>
        </Card.Body>
      </Card.Root>

      {lines.map((l, i) => (
        <BoxLineCard
          key={l.key} index={i} line={l} showErrors={showErrors} onChange={update(i)}
          onRemove={lines.length > 1 ? () => setLines(lines.filter((_, j) => j !== i)) : undefined}
        />
      ))}

      <ErrorAlert error={create.error} />
      <HStack justify="space-between" wrap="wrap" gap="2">
        <Button size="sm" variant="outline" onClick={add}><LuPlus />{t('box.addLine')}</Button>
        <Button size="sm" loading={create.isPending} onClick={save}><LuSave />{t('box.save')}</Button>
      </HStack>
    </Stack>
  );
}

/**
 * /deliveries/new: register one box line by line, phone first, matching on the spot or later. An unsent box is kept
 * as a draft in this browser for the signed-in user and restored when the page is opened again.
 * Purchasers and receivers only; system admins may look at receiving but not register boxes. */
export function DeliveryNewPage() {
  const { t } = useTranslation('receiving');
  const { canSeeReceiving } = useAccess();
  const { me } = useMe();
  return (
    <RoleGuard allow={(a) => a.canReceive} description={t(canSeeReceiving ? 'access.readOnly' : 'access.denied')}>
      {me && <NewDelivery key={me.id} userId={me.id} />}
    </RoleGuard>
  );
}
