import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';

import { json, stubApi } from '../../test/api';
import { ApiKeyDialog } from './ApiKeyDialog';

const createdAt = new Date(Date.now() - 3 * 60_000).toISOString();

function button(name: string) {
  return screen.queryByRole('button', { name });
}

describe('ApiKeyDialog', () => {
  it('generates a key, shows it once and copies it', async () => {
    const requests = stubApi((_, method) =>
      method === 'POST' ? json({ key: 'bv_secret', createdAt }, 201) : json({ createdAt: null }),
    );
    const user = userEvent.setup();
    render(<ApiKeyDialog onClose={() => undefined} />);
    expect(screen.getByRole('status')).toHaveTextContent('Loading');
    expect(await screen.findByText('There is no key yet.')).toBeVisible();
    expect(button('Revoke key')).not.toBeInTheDocument();
    expect(screen.getByText(/api\/hooks\/refresh/)).toHaveTextContent('X-API-Key');

    await user.click(screen.getByRole('button', { name: 'Generate key' }));
    expect(await screen.findByLabelText('New API key')).toHaveValue('bv_secret');
    expect(screen.getByRole('status')).toHaveTextContent('not shown again');
    expect(requests).toContain('POST /api/api-key');

    await user.click(screen.getByRole('button', { name: 'Copy' }));
    expect(await screen.findByText('Copied.')).toBeVisible();
    await expect(navigator.clipboard.readText()).resolves.toBe('bv_secret');
  });

  it('explains how to copy when the browser refuses', async () => {
    stubApi((_, method) =>
      method === 'POST' ? json({ key: 'bv_secret', createdAt }, 201) : json({ createdAt: null }),
    );
    const user = userEvent.setup();
    render(<ApiKeyDialog onClose={() => undefined} />);
    await user.click(await screen.findByRole('button', { name: 'Generate key' }));
    vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValue(new Error('denied'));
    await user.click(await screen.findByRole('button', { name: 'Copy' }));
    expect(await screen.findByText(/Copying failed/)).toBeVisible();
  });

  it('replaces and revokes an existing key', async () => {
    const requests = stubApi((_, method) => {
      if (method === 'DELETE') return new Response(null, { status: 204 });
      if (method === 'POST') return json({ key: 'bv_new', createdAt }, 201);
      return json({ createdAt });
    });
    const user = userEvent.setup();
    render(<ApiKeyDialog onClose={() => undefined} />);
    expect(await screen.findByText(/A key was created/)).toHaveTextContent('3 minutes ago');
    expect(screen.queryByLabelText('New API key')).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Replace key' }));
    expect(await screen.findByLabelText('New API key')).toHaveValue('bv_new');

    await user.click(screen.getByRole('button', { name: 'Revoke key' }));
    expect(await screen.findByText('There is no key yet.')).toBeVisible();
    expect(screen.queryByLabelText('New API key')).not.toBeInTheDocument();
    expect(requests).toContain('DELETE /api/api-key');
  });

  it('recovers from failures', async () => {
    let failing = true;
    stubApi((_, method) => {
      if (failing || method === 'POST') {
        return json({ error: { code: 'internal', message: 'Database unavailable.' } }, 500);
      }
      return json({ createdAt: null });
    });
    const user = userEvent.setup();
    render(<ApiKeyDialog onClose={() => undefined} />);
    expect(await screen.findByRole('alert')).toHaveTextContent('Database unavailable.');
    expect(button('Generate key')).not.toBeInTheDocument();

    failing = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    await user.click(await screen.findByRole('button', { name: 'Generate key' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Database unavailable.');
    expect(button('Generate key')).toBeEnabled();
  });
});
