import { render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';

import { json, overview, preview, stubApi } from '../../test/api';
import { PreviewDashboard } from './PreviewDashboard';

function card(name: string) {
  return screen.findByRole('article', { name });
}

describe('PreviewDashboard', () => {
  it('shows that it is loading', () => {
    vi.stubGlobal('fetch', () => new Promise(() => undefined));
    render(<PreviewDashboard />);
    expect(screen.getByRole('status')).toHaveTextContent('Loading previews');
  });

  it('lists previews with links, status and details', async () => {
    stubApi(() =>
      json(
        overview({
          previews: [
            preview({
              name: 'latest',
              kind: 'latest',
              ref: '',
              commit: '',
              status: 'waiting',
              message: 'No release has been published yet.',
              available: false,
              deployedAt: null,
              pullRequest: null,
            }),
            preview({ name: 'edge', kind: 'edge', ref: 'main', pullRequest: null }),
            preview({ name: 'staging', kind: 'branch', ref: 'staging', pullRequest: null }),
            preview(),
          ],
        }),
      ),
    );
    render(<PreviewDashboard />);

    const pullRequest = await card('feature-login');
    expect(within(pullRequest).getByRole('link', { name: 'feature-login' })).toHaveAttribute(
      'href',
      'https://feature-login.example.com',
    );
    expect(within(pullRequest).getByRole('link', { name: '#7 Add login' })).toBeVisible();
    expect(pullRequest).toHaveTextContent('Running');
    expect(pullRequest).toHaveTextContent('feature/login 0123456');
    expect(pullRequest).toHaveTextContent('5 minutes ago');

    const latest = await card('latest');
    expect(within(latest).queryByRole('link')).not.toBeInTheDocument();
    expect(latest).toHaveTextContent('Waiting');
    expect(latest).toHaveTextContent('No release has been published yet.');
    expect(latest).toHaveTextContent('Never');
    expect(await card('edge')).toHaveTextContent('Default branch');
    expect(await card('staging')).toHaveTextContent('Persistent branch');
  });

  it('shows which commit an image was built from, if it says so', async () => {
    stubApi(() =>
      json(
        overview({
          previews: [
            preview({ name: 'current', imageRevision: '0123456789abcdef' }),
            preview({ name: 'old', imageRevision: 'fedcba9876543210', imageOutdated: true }),
            preview({ name: 'unlabelled' }),
          ],
        }),
      ),
    );
    render(<PreviewDashboard />);
    expect(await card('current')).toHaveTextContent('built from 0123456, up to date');
    expect(await card('old')).toHaveTextContent('built from fedcba9, not the latest commit');
    expect(await card('unlabelled')).not.toHaveTextContent('built from');
  });

  it('explains an empty list', async () => {
    stubApi(() => json(overview({ previews: [], sync: { lastSuccessAt: null, error: '' } })));
    render(<PreviewDashboard />);
    expect(await screen.findByText(/No previews yet/)).toBeVisible();
  });

  it('recovers from a failed first load', async () => {
    let failing = true;
    stubApi(() =>
      failing
        ? json({ error: { code: 'internal', message: 'Database unavailable.' } }, 500)
        : json(overview()),
    );
    render(<PreviewDashboard />);
    expect(await screen.findByRole('alert')).toHaveTextContent('Database unavailable.');

    failing = false;
    await userEvent.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await card('feature-login')).toBeVisible();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('keeps the list while updates fail and recovers on its own', async () => {
    let failing = false;
    stubApi(() => (failing ? new Response('', { status: 502 }) : json(overview())));
    render(<PreviewDashboard pollInterval={20} />);
    await card('feature-login');

    failing = true;
    expect(await screen.findByRole('alert')).toHaveTextContent('may be out of date');
    expect(screen.getByRole('article', { name: 'feature-login' })).toBeVisible();

    failing = false;
    await vi.waitFor(() => {
      expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    });
  });

  it('warns when the repository cannot be read', async () => {
    stubApi(() =>
      json(overview({ sync: { lastSuccessAt: null, error: 'GitHub rate limit exceeded' } })),
    );
    render(<PreviewDashboard />);
    expect(await screen.findByRole('alert')).toHaveTextContent('GitHub rate limit exceeded');
  });

  it('deletes only after confirmation', async () => {
    const requests = stubApi((_, method) =>
      method === 'POST' ? new Response(null, { status: 202 }) : json(overview()),
    );
    const user = userEvent.setup();
    render(<PreviewDashboard />);
    const open = await screen.findByRole('button', { name: 'Delete feature-login' });

    await user.click(open);
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(requests.filter((r) => r.startsWith('POST'))).toEqual([]);
    expect(open).toHaveFocus();

    await user.click(open);
    await user.click(screen.getByRole('button', { name: 'Delete preview' }));
    await vi.waitFor(() => {
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    });
    expect(requests).toContain('POST /api/previews/feature-login/delete');
  });

  it('keeps the dialog open when a deletion fails', async () => {
    stubApi((_, method) =>
      method === 'POST'
        ? json({ error: { code: 'removing', message: 'The preview is being removed.' } }, 409)
        : json(overview()),
    );
    const user = userEvent.setup();
    render(<PreviewDashboard />);
    await user.click(await screen.findByRole('button', { name: 'Delete feature-login' }));
    await user.click(screen.getByRole('button', { name: 'Delete preview' }));

    expect(await screen.findByRole('alert')).toHaveTextContent('being removed');
    expect(screen.getByRole('button', { name: 'Delete preview' })).toBeEnabled();
  });

  it('stops, starts and restarts without confirmation', async () => {
    let current = preview();
    const requests = stubApi((path, method) => {
      if (method !== 'POST') return json(overview({ previews: [current] }));
      current = path.endsWith('/stop')
        ? preview({ status: 'stopped', requested: 'stop', available: false })
        : preview();
      return new Response(null, { status: 202 });
    });
    const user = userEvent.setup();
    render(<PreviewDashboard />);

    await user.click(await screen.findByRole('button', { name: 'Stop feature-login' }));
    const start = await screen.findByRole('button', { name: 'Start feature-login' });
    expect(await card('feature-login')).toHaveTextContent('Stopped');
    expect(screen.queryByRole('button', { name: 'Restart feature-login' })).not.toBeInTheDocument();

    await user.click(start);
    await user.click(await screen.findByRole('button', { name: 'Restart feature-login' }));
    await vi.waitFor(() => {
      expect(requests.filter((r) => r.startsWith('POST'))).toEqual(
        ['stop', 'start', 'restart'].map((action) => `POST /api/previews/feature-login/${action}`),
      );
    });
  });

  it('shows why an action failed', async () => {
    stubApi((_, method) =>
      method === 'POST'
        ? json({ error: { code: 'internal', message: 'Database unavailable.' } }, 500)
        : json(overview()),
    );
    render(<PreviewDashboard />);
    await userEvent.click(await screen.findByRole('button', { name: 'Stop feature-login' }));

    expect(await screen.findByRole('alert')).toHaveTextContent('Database unavailable.');
    expect(screen.getByRole('button', { name: 'Stop feature-login' })).toBeEnabled();
  });

  it.each([
    [{ requested: 'restart' }, 'A restart is pending.'],
    [{ requested: 'stop' }, 'Stopping is pending.'],
    [{ requested: 'delete' }, 'Deletion is pending.'],
  ] as const)('says what is pending: %o', async (state, message) => {
    stubApi(() => json(overview({ previews: [preview(state)] })));
    render(<PreviewDashboard />);
    expect(await card('feature-login')).toHaveTextContent(message);
  });

  it.each([[{ status: 'removing' }], [{ requested: 'delete' }]] as const)(
    'offers no changes to a preview that is going away: %o',
    async (state) => {
      stubApi(() => json(overview({ previews: [preview(state)] })));
      render(<PreviewDashboard />);
      for (const action of ['Stop', 'Restart', 'Delete']) {
        expect(
          await screen.findByRole('button', { name: `${action} feature-login` }),
        ).toBeDisabled();
      }
    },
  );

  it('shows logs, with retry after a failure', async () => {
    let failing = true;
    stubApi((path) => {
      if (!path.endsWith('/logs')) return json(overview());
      return failing
        ? json({ error: { code: 'logs_unavailable', message: 'No logs right now.' } }, 502)
        : json({ name: 'feature-login', logs: 'server ready' });
    });
    const user = userEvent.setup();
    render(<PreviewDashboard />);
    await user.click(await screen.findByRole('button', { name: 'Logs of feature-login' }));
    expect(await screen.findByText('No logs right now.')).toBeVisible();

    failing = false;
    await user.click(screen.getByRole('button', { name: 'Reload logs' }));
    expect(await screen.findByLabelText('Log output')).toHaveTextContent('server ready');

    await user.click(screen.getByRole('button', { name: 'Close' }));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('opens the API key dialog and returns to the button', async () => {
    stubApi((path) => (path === '/api/api-key' ? json({ createdAt: null }) : json(overview())));
    const user = userEvent.setup();
    render(<PreviewDashboard />);
    const open = screen.getByRole('button', { name: 'API key' });
    await user.click(open);
    expect(await screen.findByRole('dialog', { name: 'API key' })).toBeVisible();

    await user.click(screen.getByRole('button', { name: 'Close' }));
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(open).toHaveFocus();
  });

  it('explains empty logs', async () => {
    stubApi((path) => (path.endsWith('/logs') ? json({ name: 'x', logs: '' }) : json(overview())));
    render(<PreviewDashboard />);
    await userEvent.click(await screen.findByRole('button', { name: 'Logs of feature-login' }));
    expect(await screen.findByText('No log output yet.')).toBeVisible();
  });
});
