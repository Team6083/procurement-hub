import { act, cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeAll, describe, expect, it } from 'vitest';
import { useItems } from '../../api/batches';
import { keys } from '../../api/keys';
import i18n from '../../i18n';
import { apiError, batch, item, renderWithApi, team } from '../../test/fakeApi';
import { chooseMenuItem, closeMenu, filterOptions, openRowMenu, rowWith, selectionBar } from '../../test/dataTable';
import { ItemsTab } from './ItemsTab';
import { callerFor } from './rules';

beforeAll(() => void i18n.changeLanguage('en'));
afterEach(cleanup);

/** Opens the FilterBar popover and the Status list if closed; returns the chosen option labels and a toggle. */
async function statusChecks() {
  const list = await filterOptions('Status');
  return {
    checked: () => within(list).queryAllByRole('option').filter((o) => o.getAttribute('aria-selected') === 'true').map((o) => o.textContent),
    toggle: async (label: string) => { await act(async () => { fireEvent.click(within(list).getByRole('option', { name: label })); }); },
  };
}
/** Deselects every chosen status, i.e. shows all. */
async function showAllStatuses() {
  const s = await statusChecks();
  for (const l of s.checked()) await s.toggle(l!);
}

const ordering = batch({ status: 'purchasing', assignments: { approvers: [], purchasers: ['u1'] }, reviewConfirmation: { by: 'u1', at: '2026-01-01T00:00:00Z', purchaseOutside: false } });
const items = [item(1, { name: 'Wheel', status: 'approved', version: 4, toPurchaseQuantity: 1 }), item(2, { name: 'Gear', status: 'approved', unpurchasable: { by: 'u1', at: '2026-01-01T00:00:00Z', reason: 'x' } }), item(3, { name: 'Old', status: 'rejected' })];
const caller = (role: 'admin' | 'member' = 'member', userId = 'u1') =>
  callerFor({ id: userId, isSystemAdmin: false, isPurchaser: userId === 'u1', isReceiver: false, memberships: [{ teamId: 't1', role }] as never }, 't1');

function show(c = caller(), b = ordering, routes = {}) {
  return renderWithApi(<ItemsTab batch={b} team={team()} caller={c} items={items} nameOf={() => 'Alice'} defaultSubgroupId="g1" />, routes);
}

describe('ItemsTab status filter', () => {
  it('does not apply the to-purchase default when nothing is left to purchase, so the select and the list agree', async () => {
    const bought = [item(1, { name: 'Wheel', status: 'approved', toPurchaseQuantity: 0 }), item(2, { name: 'Old', status: 'rejected' })];
    renderWithApi(<ItemsTab batch={ordering} team={team()} caller={caller()} items={bought} nameOf={() => 'Alice'} defaultSubgroupId="g1" />, {});
    expect((await statusChecks()).checked()).toEqual([]);
    expect(rowWith('Wheel')).toBeTruthy();
    expect(rowWith('Old')).toBeTruthy();
  });
});

describe('ItemsTab unpurchasable action', () => {
  it('offers mark on unmarked approved items and undo on marked ones, in the row menu', async () => {
    show();
    await showAllStatuses();
    // The rejected row has no action.
    expect(screen.getAllByRole('button', { name: 'More actions' })).toHaveLength(2);
    expect(await openRowMenu(rowWith('Wheel'))).toEqual(['Mark unpurchasable', 'Mark as handled outside the system']);
    await closeMenu();
    expect(await openRowMenu(rowWith('Gear'))).toEqual(['Undo unpurchasable']);
    await closeMenu();
  });
  it('hides the action from non-purchasers and before the review is confirmed', () => {
    show(caller('member', 'someone'));
    expect(screen.queryByRole('button', { name: 'More actions' })).toBeNull();
    cleanup();
    show(caller(), batch({ ...ordering, status: 'reviewing', reviewConfirmation: null }));
    expect(screen.queryByRole('button', { name: 'More actions' })).toBeNull();
  });
  it('posts the reason with the item version in If-Match', async () => {
    const { calls } = show(caller(), ordering, { 'POST /items/i1/unpurchasable': item(1, { status: 'approved', version: 5 }) });
    await openRowMenu(rowWith('Wheel'));
    await chooseMenuItem('Mark unpurchasable');
    const dialog = await screen.findByRole('dialog');
    const confirm = within(dialog).getByRole('button', { name: 'Mark unpurchasable' });
    await act(async () => { fireEvent.click(confirm); });
    expect(await within(dialog).findByText('This field is required.')).toBeTruthy();
    fireEvent.change(within(dialog).getByRole('textbox'), { target: { value: 'Discontinued' } });
    fireEvent.click(confirm);
    await waitFor(() => expect(calls.some((c) => c.method === 'POST' && c.path === '/items/i1/unpurchasable')).toBe(true));
    const call = calls.find((c) => c.path === '/items/i1/unpurchasable')!;
    expect(call.body).toEqual({ reason: 'Discontinued' });
    expect(JSON.stringify(call.headers)).toContain('4');
  });
});

const reviewing = batch({ status: 'reviewing', assignments: { approvers: ['u1'], purchasers: [] } });
const reviewItems = [
  item(1, { name: 'Servo', status: 'pending' }),
  item(2, { name: 'Cable', status: 'pending' }),
  item(3, { name: 'Gear', status: 'returned' }),
  item(4, { name: 'Wheel', status: 'approved' }),
];
const showReview = (c = caller(), routes = {}) =>
  renderWithApi(<ItemsTab batch={reviewing} team={team()} caller={c} items={reviewItems} nameOf={() => 'Alice'} defaultSubgroupId="g1" />, routes);

describe('ItemsTab review workspace', () => {
  it('defaults a reviewer to pending and returned items and lets single statuses be unchecked', async () => {
    showReview();
    expect((await statusChecks()).checked()).toEqual(['Pending', 'Returned']);
    expect(rowWith('Gear')).toBeTruthy();
    expect(screen.getAllByRole('checkbox', { name: 'Select row' })).toHaveLength(3);
    await (await statusChecks()).toggle('Returned');
    expect(screen.getAllByRole('checkbox', { name: 'Select row' })).toHaveLength(2);
  });

  it('defaults an approver to pending items and lets the filter widen to all', async () => {
    showReview();
    // The preset status shows as a set filter, so the list never looks complete.
    expect(screen.getByRole('button', { name: /^Filter\s*1$/ })).toBeTruthy();
    expect((await statusChecks()).checked()).toEqual(['Pending', 'Returned']);
    expect(screen.getAllByRole('checkbox', { name: 'Select row' })).toHaveLength(3);
    await showAllStatuses();
    expect(screen.getAllByRole('checkbox', { name: 'Select row' })).toHaveLength(4);
  });

  it('does not preselect a filter for a member who cannot review, and hides the decisions', async () => {
    showReview(caller('member', 'someone'));
    expect((await statusChecks()).checked()).toEqual([]);
    expect(screen.getByText('Only approvers and team admins can review items.')).toBeTruthy();
    await act(async () => { fireEvent.click(screen.getAllByRole('checkbox', { name: 'Select row' })[0]!); });
    expect(selectionBar()).toBeTruthy();
    expect(screen.queryByRole('button', { name: /^Approve selected/ })).toBeNull();
  });

  it('approves only the selected pending items', async () => {
    const { calls } = showReview(caller(), { 'POST /batches/b1/reviews': { batch: reviewing } });
    // No decision buttons wait above or below the table before anything is picked.
    expect(screen.queryByRole('button', { name: /^Approve selected/ })).toBeNull();
    await showAllStatuses();
    const boxes = screen.getAllByRole('checkbox', { name: 'Select row' });
    await act(async () => { fireEvent.click(boxes[0]!); });
    await act(async () => { fireEvent.click(boxes[2]!); }); // returned: not decidable
    expect(screen.getByRole('button', { name: 'Approve selected' })).toBeTruthy();
    await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Approve selected' })); });
    await waitFor(() => expect(calls.find((c) => c.method === 'POST')?.body).toEqual({ decisions: [{ itemId: 'i1', decision: 'approve', version: 1 }] }));
  });

  it('returns the selection with a required comment', async () => {
    const { calls } = showReview(caller(), { 'POST /batches/b1/reviews': { batch: reviewing } });
    await act(async () => { fireEvent.click(screen.getAllByRole('checkbox', { name: 'Select row' })[0]!); });
    await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Return' })); });
    const dialog = await screen.findByRole('dialog');
    await act(async () => { fireEvent.click(within(dialog).getByRole('button', { name: 'Return' })); });
    expect(await within(dialog).findByText('This field is required.')).toBeTruthy();
    fireEvent.change(within(dialog).getByLabelText(/^Comment/), { target: { value: 'Which model?' } });
    await act(async () => { fireEvent.click(within(dialog).getByRole('button', { name: 'Return' })); });
    await waitFor(() => expect(calls.find((c) => c.method === 'POST')?.body).toEqual({ decisions: [{ itemId: 'i1', decision: 'return', version: 1, comment: 'Which model?' }] }));
  });

  it('offers return and reject on pending items and force reject on returned ones, to reviewers only', async () => {
    // An assigned approver who is no admin decides on pending items but cannot force-reject returned ones.
    showReview(caller('member'));
    await showAllStatuses();
    expect((await openRowMenu(rowWith('Servo'))).some((l) => l.startsWith('Reject'))).toBe(true);
    await closeMenu();
    expect((await openRowMenu(rowWith('Gear'))).some((l) => l.startsWith('Force reject'))).toBe(false);
    await closeMenu();
    cleanup();
    const { calls } = showReview(caller('admin'), { 'POST /items/i3/force-reject': item(3, { status: 'rejected' }) });
    await showAllStatuses();
    for (const name of ['Servo', 'Cable']) {
      const labels = await openRowMenu(rowWith(name));
      expect(labels[0]).toMatch(/^Approve/);
      expect(labels.some((l) => l.startsWith('Return'))).toBe(true);
      expect(labels.some((l) => l.startsWith('Reject'))).toBe(true);
      expect(labels.some((l) => l.startsWith('Force reject'))).toBe(false);
      await closeMenu();
    }
    expect(within(rowWith('Wheel')).queryByRole('button', { name: 'More actions' })).toBeNull();
    expect((await openRowMenu(rowWith('Gear'))).some((l) => l.startsWith('Force reject'))).toBe(true);
    await chooseMenuItem(/^Force reject/);
    const dialog = await screen.findByRole('dialog');
    fireEvent.change(within(dialog).getByLabelText(/^Reason/), { target: { value: 'Duplicate' } });
    await act(async () => { fireEvent.click(within(dialog).getByRole('button', { name: 'Force reject' })); });
    await waitFor(() => expect(calls.find((c) => c.path === '/items/i3/force-reject')?.body).toEqual({ reason: 'Duplicate' }));
  });

  it('approves a pending item straight from its row menu', async () => {
    const { calls } = showReview(caller('admin'), { 'POST /batches/b1/reviews': { batch: reviewing } });
    await showAllStatuses();
    await openRowMenu(rowWith('Servo'));
    await chooseMenuItem(/^Approve/);
    await waitFor(() => expect(calls.find((c) => c.path === '/batches/b1/reviews')?.body).toEqual({ decisions: [{ itemId: 'i1', decision: 'approve', version: 1 }] }));
  });

  it('shows the review status as an icon once purchasing has a fulfillment status', () => {
    renderWithApi(<ItemsTab batch={ordering} team={team()} caller={caller()} items={[item(1, { name: 'Wheel', status: 'approved', fulfillment: 'ordered', toPurchaseQuantity: 1 })]} nameOf={() => 'Alice'} defaultSubgroupId="g1" />, {});
    expect(screen.getByLabelText('Approved')).toBeTruthy();
    expect(screen.queryAllByText('Approved').filter((e) => e.closest('[data-scope="badge"]'))).toHaveLength(0);
  });

  it('shows why an item was marked unpurchasable under its name', () => {
    renderWithApi(<ItemsTab batch={ordering} team={team()} caller={caller()} items={[item(1, { name: 'Gear', status: 'approved', unpurchasable: { by: 'u1', at: '2026-01-01T00:00:00Z', reason: 'Discontinued' }, toPurchaseQuantity: 1 })]} nameOf={() => 'Alice'} defaultSubgroupId="g1" />, {});
    expect(screen.getByText('Unpurchasable: Discontinued')).toBeTruthy();
  });

  it('shows the purpose under the name', () => {
    renderWithApi(<ItemsTab batch={ordering} team={team()} caller={caller()} items={[item(1, { name: 'Wheel', status: 'approved', toPurchaseQuantity: 1, purpose: 'Replace the worn drive wheel', notes: 'Black, 6 in' })]} nameOf={() => 'Alice'} defaultSubgroupId="g1" />, {});
    expect(screen.getByText('Replace the worn drive wheel')).toBeTruthy();
    // Notes are marked by an info button; the text opens in its popover.
    expect(screen.getByLabelText('Notes: #1')).toBeTruthy();
  });
});

describe('ItemsTab inline quantity', () => {
  const collecting = batch({ status: 'collecting' });
  const rows = [item(1, { name: 'Wheel', quantity: 5 }), item(2, { name: 'Gear', quantity: 2 })];
  const part = <E extends HTMLElement>(name: string, p: string) => rowWith(name).querySelector<E>(`[data-scope="editable"][data-part="${p}"]`)!;
  const qty = (name: string) => part<HTMLInputElement>(name, 'input');
  const shown = (name: string) => part(name, 'preview');
  /** Open a row's quantity for editing and type into it; the editable settles after each event, hence the async acts. */
  const type = async (name: string, value: string) => {
    // In a browser focus leaves the value after a commit; jsdom leaves it on the preview, so move it away first.
    await act(async () => { shown(name).blur(); shown(name).focus(); });
    await act(async () => { fireEvent.change(qty(name), { target: { value } }); });
  };

  it('reports a failed save even when another row is saved before it returns, and resends the value when retyped', async () => {
    let wheelPuts = 0;
    const { calls } = renderWithApi(<ItemsTab batch={collecting} team={team()} caller={caller()} items={rows} nameOf={() => 'Alice'} defaultSubgroupId="g1" />, {
      'PUT /items/i1': () => (++wheelPuts === 1 ? apiError(400, 'invalid_request', { fields: [{ field: 'purpose', code: 'required', message: 'required' }] }) : item(1, { name: 'Wheel', quantity: 7, version: 2 })),
      'PUT /items/i2': item(2, { name: 'Gear', quantity: 3, version: 2 }),
    });
    await type('Wheel', '7');
    await act(async () => { fireEvent.blur(qty('Wheel')); });
    await type('Gear', '3');
    await act(async () => { fireEvent.keyDown(qty('Gear'), { key: 'Enter' }); });
    const alert = await screen.findByRole('alert');
    expect(alert.textContent).toContain('#1 Wheel: the quantity was not saved because the item has invalid data.');
    expect(alert.textContent).toContain('purpose: This field is required.');
    expect(alert.textContent).not.toContain('highlighted');
    await waitFor(() => expect(shown('Wheel').textContent).toBe('5'));
    expect(shown('Wheel').getAttribute('aria-busy')).toBe('false');
    await type('Wheel', '7');
    await act(async () => { fireEvent.blur(qty('Wheel')); });
    await waitFor(() => expect(calls.filter((c) => c.method === 'PUT' && c.path === '/items/i1')).toHaveLength(2));
    // The next successful save clears the alert.
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
  });

  it('keeps the error of one row when another row is saved later', async () => {
    renderWithApi(<ItemsTab batch={collecting} team={team()} caller={caller()} items={rows} nameOf={() => 'Alice'} defaultSubgroupId="g1" />, {
      'PUT /items/i1': apiError(400, 'invalid_request', { fields: [{ field: 'purpose', code: 'required', message: 'required' }] }),
      'PUT /items/i2': item(2, { name: 'Gear', quantity: 3, version: 2 }),
    });
    await type('Wheel', '7');
    await act(async () => { fireEvent.blur(qty('Wheel')); });
    expect((await screen.findByRole('alert')).textContent).toContain('#1 Wheel');
    await type('Gear', '3');
    await act(async () => { fireEvent.blur(qty('Gear')); });
    await waitFor(() => expect(shown('Gear').getAttribute('aria-busy')).toBe('false'));
    expect(screen.getByRole('alert').textContent).toContain('#1 Wheel');
  });

  it('unlocks the input when the refetch after a save fails', async () => {
    let gets = 0;
    function Live() {
      const { data } = useItems('b1');
      return data ? <ItemsTab batch={collecting} team={team()} caller={caller()} items={data} nameOf={() => 'Alice'} defaultSubgroupId="g1" /> : null;
    }
    renderWithApi(<Live />, {
      'GET /batches/b1/items': () => (++gets === 1 ? { items: rows } : apiError(500, 'internal_error')),
      'PUT /items/i1': item(1, { name: 'Wheel', quantity: 7, version: 2 }),
    });
    await screen.findByRole('table');
    await type('Wheel', '7');
    await act(async () => { fireEvent.blur(qty('Wheel')); });
    await waitFor(() => expect(gets).toBeGreaterThan(1));
    await waitFor(() => expect(shown('Wheel').getAttribute('aria-busy')).toBe('false'));
  });

  it('offers to resubmit a returned item saved inline, with the saved version', async () => {
    const returned = item(1, { name: 'Wheel', quantity: 5, status: 'returned', review: { decision: 'returned', by: 'u2', at: '2026-01-01T00:00:00Z', comment: 'Too many', forced: false, atVersion: 1 } });
    const { calls } = renderWithApi(<ItemsTab batch={reviewing} team={team()} caller={caller()} items={[returned]} nameOf={() => 'Alice'} defaultSubgroupId="g1" />, {
      'PUT /items/i1': { ...returned, quantity: 4, version: 2 },
      'POST /items/i1/resubmit': { ...returned, quantity: 4, status: 'pending', version: 3 },
    });
    await type('Wheel', '4');
    await act(async () => { fireEvent.blur(qty('Wheel')); });
    expect(await screen.findByText('#1 Wheel was saved. Resubmit it to send it back to the approver.')).toBeTruthy();
    await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Resubmit' })); });
    const dialog = await screen.findByRole('dialog');
    // Edited since the return, so the reply is optional.
    expect(within(dialog).getByText(/Optional because you edited the item/)).toBeTruthy();
    await act(async () => { fireEvent.click(within(dialog).getByRole('button', { name: 'Resubmit' })); });
    await waitFor(() => expect(calls.find((c) => c.path === '/items/i1/resubmit')?.headers).toMatchObject({ 'If-Match': '"2"' }));
  });
});

describe('ItemsTab grouping', () => {
  it('shows a heading per vendor when grouped by vendor', async () => {
    const vendors = [item(1, { name: 'Wheel', vendorName: 'Acme' }), item(2, { name: 'Gear', vendorName: 'Bolt' })];
    renderWithApi(<ItemsTab batch={ordering} team={team()} caller={caller()} items={vendors} nameOf={() => 'Alice'} defaultSubgroupId="g1" />, {});
    await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Group by' })); });
    await act(async () => { fireEvent.click(await screen.findByRole('menuitemradio', { name: 'Vendor' })); });
    // The heading's name is a paragraph; the vendor cells are plain text.
    expect(screen.getByText('Acme', { selector: 'p' })).toBeTruthy();
    expect(screen.getByText('Bolt', { selector: 'p' })).toBeTruthy();
    expect(screen.getAllByText('1 item')).toHaveLength(2);
    window.localStorage.clear();
  });
});

describe('ItemsTab match vendors', () => {
  const button = () => screen.queryByRole('button', { name: /Match vendors/ });
  const showItems = (items: ReturnType<typeof item>[], c = caller(), routes = {}) =>
    renderWithApi(<ItemsTab batch={ordering} team={team()} caller={c} items={items} nameOf={() => 'Alice'} defaultSubgroupId="g1" />, routes);

  it('posts with the batch version', async () => {
    const { calls, qc } = showItems([item(1, { status: 'approved', vendorName: 'Zed' })], caller(), {
      'POST /batches/b1/match-vendors': { batch: ordering, linked: [{ vendorId: 'v1', vendorName: 'Alpha', count: 1 }], unmatchedCount: 0 },
    });
    qc.setQueryData(keys.batch('b1'), ordering);
    await act(async () => { fireEvent.click(button()!); });
    await waitFor(() => expect(calls.find((c) => c.path === '/batches/b1/match-vendors')?.headers).toMatchObject({ 'If-Match': '"2"' }));
  });
  it('is hidden without a typed vendor name left to match, and from other members', () => {
    showItems([item(1, { status: 'approved', vendorId: 'v1' }), item(2, { status: 'withdrawn' })]);
    expect(button()).toBeNull();
    cleanup();
    showItems([item(1, { status: 'approved' })], caller('member', 'someone'));
    expect(button()).toBeNull();
  });
});
