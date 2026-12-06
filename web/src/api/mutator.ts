import type { ApiError } from '@team6083/ui';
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
  // Generated code passes headers as a plain object, which is what the client's auth path expects.
  const headers = { ...(init.headers as Record<string, string> | undefined) };
  if (!Object.keys(headers).some((k) => k.toLowerCase() === 'accept')) headers.Accept = 'application/json';
  const res = await current.raw(url, { ...init, headers });
  if (res.status === 204 || res.status === 202) return undefined as T;
  return (await res.json()) as T;
}

/** The error type of generated hooks (orval reads it from the mutator): every failure is thrown as an ApiError. */
// eslint-disable-next-line @typescript-eslint/no-unused-vars
export type ErrorType<_E> = ApiError;

/** The request body type of generated functions (orval reads it from the mutator). */
export type BodyType<B> = B;
