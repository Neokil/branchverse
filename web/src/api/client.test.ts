import { describe, expect, it, vi } from 'vitest';

import { json, stubApi } from '../test/api';
import { getLogs, getOverview, requestAction } from './client';

describe('API client', () => {
  it('returns the overview', async () => {
    stubApi(() => json({ repository: 'acme/app', previews: [] }));
    await expect(getOverview()).resolves.toMatchObject({ repository: 'acme/app' });
  });

  it('sends an action to the preview', async () => {
    const requests = stubApi(() => new Response(null, { status: 202 }));
    await requestAction('feature-login', 'restart');
    expect(requests).toEqual(['POST /api/previews/feature-login/restart']);
  });

  it('returns logs', async () => {
    stubApi(() => json({ name: 'edge', logs: 'ready' }));
    await expect(getLogs('edge')).resolves.toBe('ready');
  });

  it('uses the message of an API error', async () => {
    stubApi(() => json({ error: { code: 'removing', message: 'Being removed.' } }, 409));
    await expect(requestAction('x', 'stop')).rejects.toThrow('Being removed.');
  });

  it('reports the status of other failures', async () => {
    stubApi(() => new Response('Forbidden', { status: 403 }));
    await expect(requestAction('x', 'stop')).rejects.toThrow('status 403');
  });

  it('reports an unreachable server', async () => {
    vi.stubGlobal('fetch', () => Promise.reject(new TypeError('offline')));
    await expect(getOverview()).rejects.toThrow('could not be reached');
  });

  it('does not accept a sign-in page as data', async () => {
    stubApi(() => new Response('<html>Sign in</html>', { status: 200 }));
    await expect(getOverview()).rejects.toThrow('could not be reached');
  });
});
