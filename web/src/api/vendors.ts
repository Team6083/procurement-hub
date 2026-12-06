import {
  createVendor,
  deleteReferenceRate,
  putReferenceRate,
  replaceVendor,
  useListReferenceRates,
  useListVendors,
} from './generated/endpoints';
import type { VendorRequest } from './generated/model';
import type { ReferenceRate, Vendor } from './types';
import { useGuardedMutation } from './useGuardedMutation';
import { ifMatch } from './versioned';

export type VendorBody = VendorRequest;

/** GET /vendors; the list is open to every signed-in user. */
export function useVendors(includeInactive = false) {
  return useListVendors({ includeInactive: includeInactive || undefined }, { query: { select: (page) => page.items } });
}

export function useCreateVendor() {
  return useGuardedMutation<VendorBody, Vendor>({
    mutationFn: (body) => createVendor(body),
  });
}

export function usePutVendor() {
  return useGuardedMutation<{ vendor: Vendor; body: VendorBody }, Vendor>({
    mutationFn: ({ vendor, body }) => replaceVendor(vendor.id, body, ifMatch(vendor.version)),
  });
}

/** GET /reference-rates: the global rates to the base currency, readable by everyone. */
export function useReferenceRates() {
  return useListReferenceRates({ query: { select: (page) => page.items } });
}

/** PUT /reference-rates/{currency}: creates without If-Match, replaces with the rate's version. */
export function usePutRate() {
  return useGuardedMutation<{ currency: string; rateToBase: string; existing?: ReferenceRate }, ReferenceRate>({
    mutationFn: ({ currency, rateToBase, existing }) =>
      putReferenceRate(currency, { rateToBase }, existing ? ifMatch(existing.version) : {}),
  });
}

export function useDeleteRate() {
  return useGuardedMutation<ReferenceRate, void>({
    mutationFn: (rate) => deleteReferenceRate(rate.currency, ifMatch(rate.version)),
  });
}
