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
  /** Names the value, for the input; the preview reads it followed by the value. */
  label: string;
  /** A save is in flight: the value cannot be edited again until it settles. */
  busy?: boolean;
  /** The blur and Escape handling is the component's own. */
  inputProps?: Omit<Editable.InputProps, 'onBlur' | 'onKeyDown'>;
}

/**
 * A value in a table that becomes an input when clicked or focused: Enter or leaving the field commits, Escape cancels.
 * Enter and the blur that follows it commit only once.
 */
export function InlineEdit({ value, onValueChange, onCommit, onRevert, label, busy = false, inputProps, placeholder, ...rest }: Props) {
  // Set once this edit is committed, so the blur after Enter does nothing; typing again or a new edit clears it.
  const committed = useRef(false);
  // Set by Escape, so the blur that follows does not commit the reverted value; only a new edit clears it (the revert
  // itself changes the value, so it must not be cleared by typing).
  const cancelled = useRef(false);
  const commit = (typed: string) => {
    if (committed.current || cancelled.current) return;
    committed.current = true;
    onCommit(typed);
  };
  const empty = typeof placeholder === 'string' ? placeholder : placeholder?.preview;
  return (
    <Editable.Root
      size="sm" w="fit-content" submitMode="both" value={value} readOnly={busy}
      onValueChange={(e) => { committed.current = false; onValueChange(e.value); }} onValueCommit={(e) => commit(e.value)}
      onValueRevert={() => { cancelled.current = true; onRevert(); }}
      onEditChange={(e) => { if (e.edit) { committed.current = false; cancelled.current = false; } }}
      placeholder={placeholder}
      {...rest}
    >
      <Editable.Preview aria-label={`${label}: ${value || empty || ''}`} aria-busy={busy} fontVariantNumeric="tabular-nums" />
      <Editable.Input
        aria-label={label} textAlign="end" fieldSizing="content" minW="3ch" _invalid={{ focusRingColor: 'border.error' }}
        {...inputProps}
        onBlur={(e) => commit(e.currentTarget.value)}
      />
    </Editable.Root>
  );
}
