import { useInfiniteQuery, useQuery } from '@tanstack/react-query';
import { useApi } from './context';
import { keys } from './keys';
import type { Page, PartbookNameConflictItem, PartbookSupplier, ReferenceRate, Vendor } from './types';
import { useGuardedMutation } from './useGuardedMutation';
import { ifMatchHeader } from './versioned';

export interface VendorBody {
  name: string;
  aliases: string[];
  defaultCurrency: string;
  website: string;
  notes: string;
  active: boolean;
  /** PUT only: the partbook company to link; omitted or null unlinks, so an edit must send the current link. */
  partbookCompanyId?: string | null;
}

/** GET /vendors; the list is open to every signed-in user. */
export function useVendors(includeInactive = false) {
  const api = useApi();
  return useQuery({
    queryKey: keys.vendors(includeInactive),
    queryFn: async ({ signal }) => (await api.get<Page<Vendor>>('/vendors', { query: { includeInactive: includeInactive || undefined }, signal })).items,
  });
}

export function useCreateVendor() {
  const api = useApi();
  return useGuardedMutation<VendorBody, Vendor>({
    mutationFn: (body) => api.post<Vendor>('/vendors', body),
  });
}

/** POST /vendors/sync-partbook: schedules the partbook vendor sync to run now (202, no body). */
export function useSyncPartbook() {
  const api = useApi();
  return useGuardedMutation<void, void>({
    mutationFn: () => api.post<void>('/vendors/sync-partbook'),
  });
}

/** GET /partbook/suppliers with cursor paging; `q` filters by name. */
export function usePartbookSuppliers(q: string) {
  const api = useApi();
  return useInfiniteQuery({
    queryKey: keys.partbookSuppliers(q),
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam, signal }) =>
      api.get<Page<PartbookSupplier>>('/partbook/suppliers', { query: { q: q || undefined, cursor: pageParam }, signal }),
    getNextPageParam: (last) => last.nextCursor ?? undefined,
  });
}

/** GET /partbook/name-conflicts: unlinked supplier companies a local vendor shares a name with (not paged). Only for users who may edit vendors. */
export function usePartbookNameConflicts(enabled: boolean) {
  const api = useApi();
  return useQuery({
    queryKey: keys.partbookNameConflicts,
    enabled,
    queryFn: async ({ signal }) => (await api.get<{ items: PartbookNameConflictItem[] }>('/partbook/name-conflicts', { signal })).items,
  });
}

/** POST /vendors/import-from-partbook: creates a vendor linked to the company. */
export function useImportFromPartbook() {
  const api = useApi();
  return useGuardedMutation<string, Vendor>({
    mutationFn: (partbookCompanyId) => api.post<Vendor>('/vendors/import-from-partbook', { partbookCompanyId }),
  });
}

export function usePutVendor() {
  const api = useApi();
  return useGuardedMutation<{ vendor: Vendor; body: VendorBody }, Vendor>({
    mutationFn: ({ vendor, body }) => api.put<Vendor>(`/vendors/${vendor.id}`, body, { headers: ifMatchHeader(vendor.version) }),
  });
}

/** GET /reference-rates: the global rates to the base currency, readable by everyone. */
export function useReferenceRates() {
  const api = useApi();
  return useQuery({
    queryKey: keys.rates,
    queryFn: async ({ signal }) => (await api.get<Page<ReferenceRate>>('/reference-rates', { signal })).items,
  });
}

/** PUT /reference-rates/{currency}: creates without If-Match, replaces with the rate's version. */
export function usePutRate() {
  const api = useApi();
  return useGuardedMutation<{ currency: string; rateToBase: string; existing?: ReferenceRate }, ReferenceRate>({
    mutationFn: ({ currency, rateToBase, existing }) =>
      api.put<ReferenceRate>(`/reference-rates/${currency}`, { rateToBase }, existing ? { headers: ifMatchHeader(existing.version) } : undefined),
  });
}

export function useDeleteRate() {
  const api = useApi();
  return useGuardedMutation<ReferenceRate, void>({
    mutationFn: (rate) => api.delete<void>(`/reference-rates/${rate.currency}`, { headers: ifMatchHeader(rate.version) }),
  });
}
