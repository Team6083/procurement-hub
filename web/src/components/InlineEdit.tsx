import { Editable } from '@chakra-ui/react';
import { useRef } from 'react';

interface Props extends Omit<Editable.RootProps, 'value' | 'onValueChange' | 'onValueCommit' | 'onValueRevert' | 'onEditChange' | 'submitMode' | 'readOnly'> {
  /** What is shown and edited; the caller keeps it, so it decides when a draft gives way to the saved value. */
  value: string;
  onValueChange: (value: string) => void;
  /** Called once per edit, with what was typed, on Enter or when the field loses focus. */
  onCommit: (value: string) => void;
  /** Escape: the caller shows the saved value again. */
  onRevert: () => void;
  /** Names the value, for the preview and the input. */
  label: string;
  /** A save is in flight: the value cannot be edited again until it settles. */
  busy?: boolean;
  inputProps?: Editable.InputProps;
}

/**
 * A value in a table that becomes an input when clicked or focused: Enter or leaving the field commits, Escape cancels.
 * Enter and the blur that follows it commit only once.
 */
export function InlineEdit({ value, onValueChange, onCommit, onRevert, label, busy = false, inputProps, ...rest }: Props) {
  // Set once this edit has been committed or cancelled, so the blur that follows does nothing; a new edit or typing again clears it.
  const settled = useRef(false);
  const commit = (typed: string) => {
    if (settled.current) return;
    settled.current = true;
    onCommit(typed);
  };
  return (
    <Editable.Root
      size="sm" w="fit-content" submitMode="both" value={value} readOnly={busy}
      onValueChange={(e) => { settled.current = false; onValueChange(e.value); }} onValueCommit={(e) => commit(e.value)} onValueRevert={onRevert}
      onEditChange={(e) => { if (e.edit) settled.current = false; }}
      {...rest}
    >
      <Editable.Preview aria-label={label} aria-busy={busy} fontVariantNumeric="tabular-nums" />
      <Editable.Input
        aria-label={label} textAlign="end" fieldSizing="content" minW="3ch" _invalid={{ focusRingColor: 'border.error' }}
        {...inputProps}
        onKeyDown={(e) => { if (e.key === 'Escape') settled.current = true; }}
        onBlur={(e) => commit(e.currentTarget.value)}
      />
    </Editable.Root>
  );
}
