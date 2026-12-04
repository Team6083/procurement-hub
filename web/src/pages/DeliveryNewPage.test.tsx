import { act, cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { RouterProvider, createMemoryRouter } from 'react-router';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import type { Candidate } from '../api/types';
import { draftKey } from '../features/receiving/deliveryDraft';
import i18n from '../i18n';
import { me, renderWithApi, type Routes } from '../test/fakeApi';
import { DeliveryNewPage } from './DeliveryNewPage';

beforeAll(() => {
  void i18n.changeLanguage('en');
});
beforeEach(() => localStorage.clear());
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const candidate = (over: Partial<Candidate> = {}): Candidate => ({
  vendorOrderLineId: 'vol1', vendorOrderId: 'vo1', vendorOrderNumber: 12, vendorName: 'Acme', placedAt: null, lineNo: 1, name: 'Servo', sku: 'SRV-1',
  quantity: 5, receivedQuantity: 2, capacity: 3, matchedBy: 'sku', score: 1, suggestedGoodQuantity: 0, suggestedProblemQuantity: 0, ...over,
});

function open(extra: Routes = {}, userId = 'u1') {
  const router = createMemoryRouter(
    [
      { path: '/deliveries/new', element: <DeliveryNewPage /> },
      { path: '/deliveries/:id', element: <p>Delivery page</p> },
    ],
    { initialEntries: ['/deliveries/new'] },
  );
  return renderWithApi(<RouterProvider router={router} />, {
    'GET /me': me({ id: userId, isReceiver: true }),
    'GET /purchasing/match-candidates': { items: [] },
    'POST /deliveries': { id: 'd1' },
    ...extra,
  });
}

const source = () => screen.findByRole('textbox', { name: 'Source' });
const type = (el: HTMLElement, value: string) => fireEvent.change(el, { target: { value } });

const storedDraft = (over: Record<string, unknown> = {}) =>
  JSON.stringify({
    v: 1, receivedAt: '2026-11-30', source: 'Acme', note: 'left at the door',
    lines: [{ sku: 'SRV-1', name: '', good: '2', problem: '0', problemType: '', problemNote: '', chosen: [] }],
    ...over,
  });

describe('new delivery draft', () => {
  it('is written after typing and restored after a remount, with a notice', async () => {
    const first = open();
    type(await source(), 'Acme');
    await waitFor(() => expect(localStorage.getItem(draftKey('u1'))).toContain('Acme'));
    first.unmount();

    open();
    expect(((await source()) as HTMLInputElement).value).toBe('Acme');
    expect(screen.getByText('Draft restored')).toBeTruthy();
  });

  it('writes the latest input when the page is left before the debounce fires', async () => {
    const first = open();
    type(await source(), 'Carrier');
    first.unmount();
    expect(localStorage.getItem(draftKey('u1'))).toContain('Carrier');
  });

  it('does not store an untouched form', async () => {
    const first = open();
    await source();
    await act(() => new Promise((r) => setTimeout(r, 500)));
    first.unmount();
    expect(localStorage.getItem(draftKey('u1'))).toBeNull();
  });

  it('is cleared after a successful save', async () => {
    localStorage.setItem(draftKey('u1'), storedDraft());
    const { calls } = open();
    await screen.findByText('Draft restored');
    fireEvent.click(screen.getByRole('button', { name: 'Save box' }));
    await screen.findByText('Delivery page');
    expect(calls.find((c) => c.method === 'POST')?.body).toMatchObject({ receivedAt: '2026-11-30', source: 'Acme', note: 'left at the door' });
    expect(localStorage.getItem(draftKey('u1'))).toBeNull();
  });

  it('can be discarded, which clears storage and resets the form', async () => {
    localStorage.setItem(draftKey('u1'), storedDraft());
    open();
    fireEvent.click(await screen.findByRole('button', { name: 'Discard draft' }));
    expect(screen.queryByText('Draft restored')).toBeNull();
    expect(((await source()) as HTMLInputElement).value).toBe('');
    expect((within(screen.getByRole('region', { name: 'Line 1' })).getByRole('textbox', { name: 'SKU' }) as HTMLInputElement).value).toBe('');
    await act(() => new Promise((r) => setTimeout(r, 500)));
    expect(localStorage.getItem(draftKey('u1'))).toBeNull();
  });

  it('is not shown to another user on the same browser', async () => {
    localStorage.setItem(draftKey('u1'), storedDraft());
    open({}, 'u2');
    expect(((await source()) as HTMLInputElement).value).toBe('');
    expect(screen.queryByText('Draft restored')).toBeNull();
    expect(localStorage.getItem(draftKey('u1'))).not.toBeNull();
  });

  it('ignores corrupt JSON and an unknown version', async () => {
    localStorage.setItem(draftKey('u1'), '{not json');
    const first = open();
    expect(((await source()) as HTMLInputElement).value).toBe('');
    expect(screen.queryByText('Draft restored')).toBeNull();
    first.unmount();

    localStorage.setItem(draftKey('u1'), storedDraft({ v: 2 }));
    open();
    expect(((await source()) as HTMLInputElement).value).toBe('');
    expect(localStorage.getItem(draftKey('u1'))).toBeNull();
  });

  it('works when storage throws', async () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('SecurityError');
    });
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('QuotaExceededError');
    });
    vi.spyOn(Storage.prototype, 'removeItem').mockImplementation(() => {
      throw new Error('SecurityError');
    });
    const { calls, unmount } = open();
    type(await source(), 'Acme');
    type(within(screen.getByRole('region', { name: 'Line 1' })).getByRole('textbox', { name: 'SKU' }), 'X-1');
    await act(() => new Promise((r) => setTimeout(r, 500)));
    fireEvent.click(screen.getByRole('button', { name: 'Save box' }));
    await screen.findByText('Delivery page');
    expect(calls.find((c) => c.method === 'POST')?.body).toMatchObject({ source: 'Acme' });
    unmount();
  });

  it('drops picked order lines that are no longer open and uses current capacity', async () => {
    localStorage.setItem(
      draftKey('u1'),
      storedDraft({
        lines: [{ sku: 'SRV-1', name: '', good: '5', problem: '0', problemType: '', problemNote: '', chosen: [{ vendorOrderLineId: 'gone', capacity: 4 }, { vendorOrderLineId: 'vol1', capacity: 9 }] }],
      }),
    );
    const { calls } = open({ 'GET /purchasing/match-candidates': { items: [candidate()] } });
    await screen.findByText('Gets 3 good, 0 with a problem');
    fireEvent.click(screen.getByRole('button', { name: 'Save box' }));
    await screen.findByText('Delivery page');
    const body = calls.find((c) => c.method === 'POST')?.body as { lines: { matches?: unknown[] }[] };
    expect(body.lines[0]?.matches).toEqual([{ vendorOrderLineId: 'vol1', goodQuantity: 3, problemQuantity: 0 }]);
  });

  it('is cleared when the save succeeds after the page was already left', async () => {
    localStorage.setItem(draftKey('u1'), storedDraft());
    const { calls, unmount } = open();
    await screen.findByText('Draft restored');
    fireEvent.click(screen.getByRole('button', { name: 'Save box' }));
    unmount();
    await waitFor(() => expect(calls.some((c) => c.method === 'POST')).toBe(true));
    await act(() => new Promise((r) => setTimeout(r, 100)));
    expect(localStorage.getItem(draftKey('u1'))).toBeNull();
  });

  it('prunes stale picks on several lines in the same render', async () => {
    const line = { sku: 'SRV-1', name: '', good: '5', problem: '0', problemType: '', problemNote: '', chosen: [{ vendorOrderLineId: 'gone', capacity: 4 }, { vendorOrderLineId: 'vol1', capacity: 9 }] };
    localStorage.setItem(draftKey('u1'), storedDraft({ lines: [line, line] }));
    const { calls } = open({ 'GET /purchasing/match-candidates': { items: [candidate()] } });
    await waitFor(() => expect(screen.getAllByText('Gets 3 good, 0 with a problem')).toHaveLength(2));
    fireEvent.click(screen.getByRole('button', { name: 'Save box' }));
    await screen.findByText('Delivery page');
    const body = calls.find((c) => c.method === 'POST')?.body as { lines: { matches?: unknown[] }[] };
    const only = [{ vendorOrderLineId: 'vol1', goodQuantity: 3, problemQuantity: 0 }];
    expect(body.lines.map((l) => l.matches)).toEqual([only, only]);
  });

  it('writes at once when the page is hidden or left, while still mounted', async () => {
    open();
    type(await source(), 'Hidden');
    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden');
    document.dispatchEvent(new Event('visibilitychange'));
    expect(localStorage.getItem(draftKey('u1'))).toContain('Hidden');
    visibility.mockRestore();

    type(await source(), 'Pagehide');
    window.dispatchEvent(new Event('pagehide'));
    expect(localStorage.getItem(draftKey('u1'))).toContain('Pagehide');
  });
});
