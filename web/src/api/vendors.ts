import {
  createVendor,
  deleteReferenceRate,
  putReferenceRate,
  replaceVendor,
  syncVendorsFromPartbook,
  useListPartbookNameConflicts,
  useListReferenceRates,
  useListVendors,
} from './generated/endpoints';
import type { VendorRequest } from './generated/model';
import type { ReferenceRate, Vendor } from './types';
import { useGuardedMutation } from './useGuardedMutation';
import { ifMatch } from './versioned';

export type VendorBody = VendorRequest;

/** `select` for list queries: a stable function, so the query does not re-run it on every render. */
const items = <T,>(page: { items: T[] }) => page.items;

/** GET /vendors; the list is open to every signed-in user. */
export function useVendors(includeInactive = false) {
  return useListVendors({ includeInactive: includeInactive || undefined }, { query: { select: items } });
}

export function useCreateVendor() {
  return useGuardedMutation<VendorBody, Vendor>({
    mutationFn: (body) => createVendor(body),
  });
}

/** POST /vendors/sync-partbook: schedules the partbook vendor sync to run now (202, no body). */
export function useSyncPartbook() {
  return useGuardedMutation<void, void>({
    mutationFn: () => syncVendorsFromPartbook(),
  });
}

/** GET /partbook/name-conflicts: unlinked supplier companies a local vendor shares a name with (not paged). Only for users who may edit vendors. */
export function usePartbookNameConflicts(enabled: boolean) {
  return useListPartbookNameConflicts({ query: { enabled, select: items } });
}

export function usePutVendor() {
  return useGuardedMutation<{ vendor: Vendor; body: VendorBody }, Vendor>({
    mutationFn: ({ vendor, body }) => replaceVendor(vendor.id, body, ifMatch(vendor.version)),
  });
}

/** GET /reference-rates: the global rates to the base currency, readable by everyone. */
export function useReferenceRates() {
  return useListReferenceRates({ query: { select: items } });
}

/** PUT /reference-rates/{currency}: creates with `If-None-Match: *`, replaces with `If-Match` (the rate's version). */
export function usePutRate() {
  return useGuardedMutation<{ currency: string; rateToBase: string; existing?: ReferenceRate }, ReferenceRate>({
    mutationFn: ({ currency, rateToBase, existing }) =>
      putReferenceRate(currency, { rateToBase }, existing ? ifMatch(existing.version) : { 'If-None-Match': '*' }),
  });
}

export function useDeleteRate() {
  return useGuardedMutation<ReferenceRate, void>({
    mutationFn: (rate) => deleteReferenceRate(rate.currency, ifMatch(rate.version)),
  });
}
