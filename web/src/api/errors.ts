import { apiErrorMessage, ApiError, resolveUiLocale } from '@team6083/ui';
import i18next, { type TFunction } from 'i18next';
import type { FieldError, ItemVersionResult } from './generated/model';

/** The per-field errors of a 400 invalid_request (`details.fields`); empty for any other error. */
export function fieldErrorsOf(err: unknown): FieldError[] {
  if (!(err instanceof ApiError) || err.code !== 'invalid_request' || !Array.isArray(err.details.fields)) return [];
  return err.details.fields.filter((f): f is FieldError => typeof f === 'object' && f !== null && typeof f.field === 'string');
}

/** The ids of the items a 412 `version_conflict` from the review batch names as stale (`details.items`); empty otherwise. */
export function staleItemIdsOf(err: unknown): string[] {
  if (!(err instanceof ApiError) || err.code !== 'version_conflict' || !Array.isArray(err.details.items)) return [];
  return err.details.items
    .filter((i): i is ItemVersionResult => typeof i === 'object' && i !== null && typeof i.itemId === 'string' && i.stale === true)
    .map((i) => i.itemId);
}

/** Localized text for one field error, by its code; the server's English message when the code is not known. */
export function fieldErrorText(t: TFunction, f: FieldError): string {
  const key = `errors:fieldCodes.${f.code}`;
  return i18next.exists(key) ? t(key) : f.message;
}

/** Localized text for an error: the app's own codes from errors.json, everything else (standard codes, network) from the package. */
export function errorMessage(t: TFunction, err: unknown): string {
  if (err instanceof ApiError) {
    // Refused by the client while the server runs a newer build.
    if (err.code === 'app_outdated') return t('errors:versionMismatch');
    // Details such as `remaining` and `lineNo` (line_quantity_exceeded) fill the message's placeholders.
    const vars = Object.fromEntries(Object.entries(err.details).filter(([, v]) => typeof v === 'string' || typeof v === 'number'));
    // With a string `details.value` (the clashing value of subgroup_name_conflict), a code that has a `_value`
    // text uses it to name the value; other codes keep their plain text.
    const key = `errors:codes.${err.code}`;
    const withValue = typeof err.details.value === 'string' && i18next.exists(`${key}_value`);
    if (i18next.exists(key)) return t(withValue ? `${key}_value` : key, vars);
  }
  return apiErrorMessage(err, resolveUiLocale(i18next.language));
}
