import { Alert, Button, List } from '@chakra-ui/react';
import { useTranslation } from 'react-i18next';
import { ApiError } from '@team6083/ui';
import { errorMessage, fieldErrorsOf, fieldErrorText, staleItemIdsOf } from '../api/errors';
import { isVersionConflict } from '../api/versioned';

interface Props {
  error: unknown;
  /**
   * For a form that keeps the user's edits through a version conflict: the alert says so and offers this action
   * to throw the edits away and show the latest version instead.
   */
  onDiscard?: () => void;
  /** Replaces the generic invalid_request text, which points at highlighted fields, where there is no form to highlight. */
  invalidText?: string | null;
  /** The items of a review request, to name the stale ones when the server answers 412 with `details.items`. */
  items?: { id: string; seqNo: number; name: string }[];
}

/** Localized error box. For invalid_request the per-field server messages are listed too. */
export function ErrorAlert({ error, onDiscard, invalidText, items }: Props) {
  const { t } = useTranslation();
  if (!error) return null;
  const invalid = error instanceof ApiError && error.code === 'invalid_request';
  const fields = fieldErrorsOf(error);
  const stale = staleItemIdsOf(error);
  const keptEdits = !!onDiscard && isVersionConflict(error);
  return (
    <Alert.Root status="error" role="alert">
      <Alert.Indicator />
      <Alert.Content>
        <Alert.Description>{keptEdits ? t('errors:conflictKeptEdits') : invalid && invalidText ? invalidText : errorMessage(t, error)}</Alert.Description>
        {stale.length > 0 && (
          <>
            <Alert.Description>{t('errors:staleItems')}</Alert.Description>
            <List.Root textStyle="sm" mt="1" ps="4">
              {stale.map((id) => {
                const it = items?.find((i) => i.id === id);
                return <List.Item key={id}>{it ? `#${it.seqNo} ${it.name}` : id}</List.Item>;
              })}
            </List.Root>
          </>
        )}
        {fields.length > 0 && (
          <List.Root textStyle="sm" mt="1" ps="4">
            {fields.map((f) => (
              <List.Item key={`${f.field}:${f.code}`}>
                {f.field}: {fieldErrorText(t, f)}
              </List.Item>
            ))}
          </List.Root>
        )}
      </Alert.Content>
      {keptEdits && (
        <Button size="xs" variant="outline" alignSelf="center" onClick={onDiscard}>{t('actions.discardChanges')}</Button>
      )}
    </Alert.Root>
  );
}
