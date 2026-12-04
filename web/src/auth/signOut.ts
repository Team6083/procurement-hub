import { clearAllDrafts } from '../features/receiving/deliveryDraft';

/** An explicit sign-out: drops what this app keeps in the browser for signed-in users, then signs out at the provider. */
export function signOut(signoutRedirect: () => Promise<void>): Promise<void> {
  clearAllDrafts();
  return signoutRedirect();
}
