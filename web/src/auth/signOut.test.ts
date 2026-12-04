import { afterEach, describe, expect, it, vi } from 'vitest';
import { draftKey } from '../features/receiving/deliveryDraft';
import { signOut } from './signOut';

afterEach(() => {
  vi.restoreAllMocks();
  localStorage.clear();
});

describe('signOut', () => {
  it('removes every delivery draft before redirecting and keeps other keys', async () => {
    localStorage.setItem(draftKey('u1'), '{}');
    localStorage.setItem(draftKey('u2'), '{}');
    localStorage.setItem('other', 'kept');
    const redirect = vi.fn(() => {
      expect(localStorage.getItem(draftKey('u1'))).toBeNull();
      expect(localStorage.getItem(draftKey('u2'))).toBeNull();
      return Promise.resolve();
    });
    await signOut(redirect);
    expect(redirect).toHaveBeenCalledOnce();
    expect(localStorage.getItem('other')).toBe('kept');
  });

  it('still signs out when storage throws', async () => {
    vi.spyOn(Storage.prototype, 'key').mockImplementation(() => {
      throw new Error('SecurityError');
    });
    localStorage.setItem(draftKey('u1'), '{}');
    const redirect = vi.fn(() => Promise.resolve());
    await signOut(redirect);
    expect(redirect).toHaveBeenCalledOnce();
  });
});
