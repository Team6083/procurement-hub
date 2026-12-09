import { act, cleanup, fireEvent } from '@testing-library/react';
import { useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { renderUI } from '../test/render';
import { InlineEdit } from './InlineEdit';

afterEach(cleanup);

function Harness({ onCommit, initial = '5' }: { onCommit: (v: string) => void; initial?: string }) {
  const [value, setValue] = useState(initial);
  return <InlineEdit label="Quantity" value={value} onValueChange={setValue} onCommit={onCommit} onRevert={() => setValue(initial)} />;
}

const preview = () => document.querySelector<HTMLElement>('[data-scope="editable"][data-part="preview"]')!;
const input = () => document.querySelector<HTMLInputElement>('[data-scope="editable"][data-part="input"]')!;
// The editable's state machine settles after each event, hence the async acts.
const type = async (value: string) => {
  await act(async () => preview().focus());
  await act(async () => { fireEvent.change(input(), { target: { value } }); });
};

describe('InlineEdit', () => {
  it('commits once for Enter and the blur that follows', async () => {
    const onCommit = vi.fn();
    renderUI(<Harness onCommit={onCommit} />);
    await type('7');
    await act(async () => { fireEvent.keyDown(input(), { key: 'Enter' }); });
    fireEvent.blur(input());
    expect(onCommit).toHaveBeenCalledTimes(1);
    expect(onCommit).toHaveBeenCalledWith('7');
  });

  it('does not commit on the blur after Escape', async () => {
    const onCommit = vi.fn();
    renderUI(<Harness onCommit={onCommit} />);
    await type('7');
    await act(async () => { fireEvent.keyDown(input(), { key: 'Escape' }); });
    fireEvent.blur(input());
    expect(onCommit).not.toHaveBeenCalled();
    expect(preview().textContent).toBe('5');
  });

  it('names the value along with what it is', () => {
    renderUI(<Harness onCommit={vi.fn()} />);
    expect(preview().getAttribute('aria-label')).toBe('Quantity: 5');
  });
});
