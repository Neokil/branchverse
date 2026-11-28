// The only place that talks to the API. Types come from api/openapi.yaml.
import createClient from 'openapi-fetch';

import type { components, operations, paths } from './schema';

export type Overview = components['schemas']['Overview'];
export type Preview = components['schemas']['Preview'];
export type PreviewStatus = Preview['status'];
export type PreviewAction = operations['requestAction']['parameters']['path']['action'];
export type ApiKeyStatus = components['schemas']['ApiKeyStatus'];
export type NewApiKey = components['schemas']['NewApiKey'];

const TIMEOUT_MS = 20_000;

export class ApiError extends Error {
  override name = 'ApiError';
}

/** The text to show for a failed request. */
export function errorText(cause: unknown): string {
  return cause instanceof Error ? cause.message : 'The request failed.';
}

const client = createClient<paths>({
  baseUrl: window.location.origin,
  // Resolved on every call, so that tests can replace fetch.
  fetch: (request) => globalThis.fetch(request),
});

interface Result<T> {
  data?: T;
  error?: unknown;
  response: Response;
}

async function send<T>(request: (signal: AbortSignal) => Promise<Result<T>>, signal?: AbortSignal) {
  const timeout = AbortSignal.timeout(TIMEOUT_MS);
  let result: Result<T>;
  try {
    result = await request(signal ? AbortSignal.any([signal, timeout]) : timeout);
  } catch (cause) {
    // Covers network failures, timeouts and answers that are not valid JSON.
    throw new ApiError('Branchverse could not be reached.', { cause });
  }
  if (!result.response.ok) {
    throw new ApiError(errorMessage(result.error, result.response.status));
  }
  return result.data;
}

function errorMessage(body: unknown, status: number): string {
  if (typeof body === 'object' && body !== null && 'error' in body) {
    const detail = body.error;
    if (typeof detail === 'object' && detail !== null && 'message' in detail) {
      return String(detail.message);
    }
  }
  return `The request failed with status ${status}.`;
}

function required<T>(data: T | undefined): T {
  // A proxy with an expired sign-in may answer with a page instead of data.
  if (typeof data !== 'object' || data === null) {
    throw new ApiError('The answer was not understood. Reload the page to sign in again.');
  }
  return data;
}

export async function getOverview(signal?: AbortSignal): Promise<Overview> {
  return required(await send((s) => client.GET('/api/previews', { signal: s }), signal));
}

export async function requestAction(name: string, action: PreviewAction): Promise<void> {
  await send((signal) =>
    client.POST('/api/previews/{name}/{action}', {
      params: { path: { name, action } },
      parseAs: 'text',
      signal,
    }),
  );
}

export async function getLogs(name: string, signal?: AbortSignal): Promise<string> {
  const data = await send(
    (s) => client.GET('/api/previews/{name}/logs', { params: { path: { name } }, signal: s }),
    signal,
  );
  return required(data).logs;
}

export async function getApiKey(signal?: AbortSignal): Promise<ApiKeyStatus> {
  return required(await send((s) => client.GET('/api/api-key', { signal: s }), signal));
}

/** Replaces the current key. The returned key cannot be read again. */
export async function createApiKey(): Promise<NewApiKey> {
  return required(await send((signal) => client.POST('/api/api-key', { signal })));
}

export async function revokeApiKey(): Promise<void> {
  await send((signal) => client.DELETE('/api/api-key', { parseAs: 'text', signal }));
}
