import { vi } from 'vitest';

import type { Overview, Preview } from '../api/client';

export function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

/** Replaces fetch and records every request as "METHOD /path". */
export function stubApi(respond: (path: string, method: string) => Response): string[] {
  const requests: string[] = [];
  vi.stubGlobal('fetch', (request: Request) => {
    const url = new URL(request.url);
    requests.push(`${request.method} ${url.pathname}`);
    return Promise.resolve(respond(url.pathname, request.method));
  });
  return requests;
}

export function preview(overrides: Partial<Preview> = {}): Preview {
  return {
    name: 'feature-login',
    kind: 'pull_request',
    ref: 'feature/login',
    imageTag: 'feature-login',
    url: 'https://feature-login.example.com',
    status: 'running',
    message: '',
    available: true,
    resetPending: false,
    commit: '0123456789abcdef',
    deployedCommit: '0123456789abcdef',
    imageRevision: '',
    imageOutdated: false,
    deployedAt: new Date(Date.now() - 5 * 60_000).toISOString(),
    pullRequest: { number: 7, title: 'Add login', url: 'https://github.com/acme/app/pull/7' },
    ...overrides,
  };
}

export function overview(overrides: Partial<Overview> = {}): Overview {
  return {
    repository: 'acme/app',
    repositoryUrl: 'https://github.com/acme/app',
    sync: { lastSuccessAt: new Date().toISOString(), error: '' },
    previews: [preview()],
    ...overrides,
  };
}
