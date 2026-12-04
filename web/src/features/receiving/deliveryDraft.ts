import { useEffect, useRef } from 'react';
import { z } from 'zod';
import { emptyLine, type BoxLineDraft } from './BoxLineCard';

/**
 * An unsent new delivery (/deliveries/new), kept in localStorage so a reload, a back navigation or a phone browser
 * discarding the tab does not lose it. localStorage, not sessionStorage: some phone browsers start a discarded tab
 * with a fresh session storage. The key carries the signed-in user's id, so another person on the same browser does
 * not see it, and the stored shape carries a version: anything that does not parse as this version is dropped.
 * It holds exactly what the form holds and nothing else.
 */
export interface DeliveryDraft {
  receivedAt: string;
  source: string;
  note: string;
  lines: BoxLineDraft[];
}

const VERSION = 1;
const DEBOUNCE_MS = 400;

const KEY_PREFIX = 'procurement-hub.deliveryDraft.';
export const draftKey = (userId: string) => `${KEY_PREFIX}${userId}`;

const stored = z.object({
  v: z.literal(VERSION),
  receivedAt: z.string(),
  source: z.string(),
  note: z.string(),
  lines: z
    .array(
      z.object({
        sku: z.string(),
        name: z.string(),
        good: z.string(),
        problem: z.string(),
        problemType: z.enum(['', 'damaged', 'wrong_item']),
        problemNote: z.string(),
        chosen: z.array(z.object({ vendorOrderLineId: z.string(), capacity: z.number() })),
      }),
    )
    .min(1),
});

/** True when the form holds nothing worth keeping: no source or note and only untouched lines (the date alone does not count). */
export function isEmptyDraft(d: DeliveryDraft): boolean {
  const blank = emptyLine('');
  return (
    !d.source.trim() && !d.note.trim() &&
    d.lines.every((l) => !l.sku.trim() && !l.name.trim() && l.good === blank.good && l.problem === blank.problem && !l.problemType && !l.problemNote.trim() && l.chosen.length === 0)
  );
}

/** The user's stored draft with fresh line keys from `key`, or null when there is none, it is unreadable or storage is unavailable. */
export function loadDraft(userId: string, key: (i: number) => string): DeliveryDraft | null {
  try {
    const raw = window.localStorage.getItem(draftKey(userId));
    if (raw === null) return null;
    const parsed = stored.safeParse(JSON.parse(raw));
    if (!parsed.success) {
      clearDraft(userId);
      return null;
    }
    const { receivedAt, source, note, lines } = parsed.data;
    return { receivedAt, source, note, lines: lines.map((l, i) => ({ ...l, key: key(i) })) };
  } catch {
    clearDraft(userId);
    return null;
  }
}

/** Stores the draft, or removes it when the form is empty. Failures (private mode, full or disabled storage) are ignored. */
export function writeDraft(userId: string, d: DeliveryDraft) {
  if (isEmptyDraft(d)) {
    clearDraft(userId);
    return;
  }
  try {
    const value = {
      v: VERSION, receivedAt: d.receivedAt, source: d.source, note: d.note,
      lines: d.lines.map(({ sku, name, good, problem, problemType, problemNote, chosen }) => ({
        sku, name, good, problem, problemType, problemNote,
        chosen: chosen.map(({ vendorOrderLineId, capacity }) => ({ vendorOrderLineId, capacity })),
      })),
    };
    window.localStorage.setItem(draftKey(userId), JSON.stringify(value));
  } catch {
    // The form works without a draft.
  }
}

export function clearDraft(userId: string) {
  try {
    window.localStorage.removeItem(draftKey(userId));
  } catch {
    // Nothing to clear without storage.
  }
}

/** Removes every user's draft from this browser, on an explicit sign-out (not on token expiry or a reload). */
export function clearAllDrafts() {
  try {
    const keys: string[] = [];
    for (let i = 0; i < window.localStorage.length; i++) {
      const k = window.localStorage.key(i);
      if (k?.startsWith(KEY_PREFIX)) keys.push(k);
    }
    keys.forEach((k) => window.localStorage.removeItem(k));
  } catch {
    // Nothing to clear without storage.
  }
}

/**
 * Writes the draft a moment after it stops changing, and at once when the page is hidden or left. `stop` ends
 * writing for good (after a successful save) and drops the stored draft.
 */
export function useDraftAutosave(userId: string, draft: DeliveryDraft) {
  const pending = useRef<(() => void) | null>(null);
  const stopped = useRef(false);

  useEffect(() => {
    const write = () => {
      pending.current = null;
      if (!stopped.current) writeDraft(userId, draft);
    };
    pending.current = write;
    const id = setTimeout(write, DEBOUNCE_MS);
    return () => clearTimeout(id);
  }, [userId, draft]);

  useEffect(() => {
    const flush = () => pending.current?.();
    const onVisibility = () => {
      if (document.visibilityState === 'hidden') flush();
    };
    window.addEventListener('pagehide', flush);
    document.addEventListener('visibilitychange', onVisibility);
    return () => {
      window.removeEventListener('pagehide', flush);
      document.removeEventListener('visibilitychange', onVisibility);
      flush();
    };
  }, []);

  return {
    stop: () => {
      stopped.current = true;
      pending.current = null;
      clearDraft(userId);
    },
  };
}
