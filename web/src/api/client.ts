import { isMissingRole, readApiError } from '@team6083/ui';
import { setGeneratedClient } from './mutator';

export interface ApiClientOptions {
  /** Base URL of the API origin, e.g. https://api.example.org (no /api/v1 suffix). */
  baseUrl: string;
  /** Returns the current access token, or undefined when unauthenticated. */
  getToken: () => Promise<string | undefined> | string | undefined;
  /** Attempts one token renewal; returns the new access token or undefined on failure. */
  renew: () => Promise<string | undefined>;
  /** Called when authentication cannot be recovered (starts signinRedirect). */
  onAuthFailure: () => void | Promise<void>;
  /** Called when the API answers 403 missing_role: the user lacks ALLOWED_ROLES. */
  onMissingRole?: () => void;
  /** The fetch to use; the app passes useCommitCheckedFetch(), which flags a newer server build and refuses writes then. */
  fetchImpl?: typeof fetch;
}

export interface RequestOptions {
  query?: Record<string, string | number | boolean | undefined>;
  body?: unknown;
  headers?: Record<string, string>;
  signal?: AbortSignal;
  /** Set false for unauthenticated endpoints such as GET /meta. */
  auth?: boolean;
}

export type ApiClient = ReturnType<typeof createApiClient>;

/** A request as plain values, so it can be sent again after a token renewal. */
interface Outgoing {
  url: string;
  method: string;
  headers: Record<string, string>;
  body: string | undefined;
  signal: AbortSignal | undefined;
}

function flatten(url: string, init: RequestInit = {}): Outgoing {
  return {
    url,
    method: init.method ?? 'GET',
    headers: { ...(init.headers as Record<string, string> | undefined) },
    body: init.body == null ? undefined : String(init.body),
    signal: init.signal ?? undefined,
  };
}

export function createApiClient(opts: ApiClientOptions) {
  const doFetch = opts.fetchImpl ?? ((...a: Parameters<typeof fetch>) => fetch(...a));

  function send(o: Outgoing, token: string | undefined) {
    const headers = { ...o.headers };
    if (token) headers.Authorization = `Bearer ${token}`;
    return doFetch(o.url, { method: o.method, headers, body: o.body, signal: o.signal });
  }

  /**
   * The app's fetch: adds the bearer token, renews once on 401 (then starts a new sign-in), reports 403 missing_role
   * and throws ApiError for every non-2xx answer, so callers only ever see successful responses.
   */
  async function authedFetch(url: string, init?: RequestInit, useAuth = true): Promise<Response> {
    const o = flatten(url, init);
    let res = await send(o, useAuth ? await opts.getToken() : undefined);
    if (res.status === 401 && useAuth) {
      const renewed = await opts.renew().catch(() => undefined);
      if (renewed) res = await send(o, renewed);
      if (!renewed || res.status === 401) {
        await opts.onAuthFailure();
        throw await readApiError(res);
      }
    }
    if (!res.ok) {
      const err = await readApiError(res);
      if (isMissingRole(err)) opts.onMissingRole?.();
      throw err;
    }
    return res;
  }

  function buildUrl(path: string, query: RequestOptions['query']): string {
    const url = new URL(`/api/v1${path}`, opts.baseUrl);
    for (const [k, v] of Object.entries(query ?? {})) {
      if (v !== undefined) url.searchParams.set(k, String(v));
    }
    return url.toString();
  }

  /** Untyped request; kept for resources not yet moved to the generated client. */
  async function request<T>(method: string, path: string, o: RequestOptions = {}): Promise<T> {
    const headers: Record<string, string> = { Accept: 'application/json', ...o.headers };
    if (o.body !== undefined) headers['Content-Type'] = 'application/json';
    const res = await authedFetch(
      buildUrl(path, o.query),
      { method, headers, body: o.body === undefined ? undefined : JSON.stringify(o.body), signal: o.signal },
      o.auth !== false,
    );
    if (res.status === 204 || res.status === 202) return undefined as T;
    return (await res.json()) as T;
  }

  const client = {
    /** Sends `path` (after /api/v1, query string included) through the auth path; used by src/api/generated. */
    raw: (path: string, init: RequestInit) => authedFetch(new URL(`/api/v1${path}`, opts.baseUrl).toString(), init),
    request,
    get: <T>(path: string, o?: RequestOptions) => request<T>('GET', path, o),
    post: <T>(path: string, body?: unknown, o?: RequestOptions) => request<T>('POST', path, { ...o, body }),
    put: <T>(path: string, body?: unknown, o?: RequestOptions) => request<T>('PUT', path, { ...o, body }),
    patch: <T>(path: string, body?: unknown, o?: RequestOptions) => request<T>('PATCH', path, { ...o, body }),
    delete: <T>(path: string, o?: RequestOptions) => request<T>('DELETE', path, o),
  };
  setGeneratedClient(client);
  return client;
}
