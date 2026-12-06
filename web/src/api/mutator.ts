import type { ApiClient } from './client';

let current: ApiClient | undefined;

/**
 * Makes `client` the one the generated request functions and hooks (src/api/generated) send through. The app has
 * one client; createApiClient registers each new client, so tests that build their own get theirs.
 */
export function setGeneratedClient(client: ApiClient): void {
  current = client;
}

/** The fetch the generated code calls (orval `mutator`): `url` is the path after /api/v1, with its query string. */
export async function apiFetch<T>(url: string, init: RequestInit): Promise<T> {
  if (!current) throw new Error('API client not created');
  const res = await current.raw(url, init);
  if (res.status === 204) return undefined as T;
  return (await res.json()) as T;
}
