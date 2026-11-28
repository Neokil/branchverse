import { useEffect, useState } from 'react';

import { createApiKey, getApiKey, revokeApiKey } from '../../api/client';
import { Dialog } from '../../components/Dialog';
import { RelativeTime } from '../../components/RelativeTime';

type State =
  | { kind: 'loading' }
  | { kind: 'failed'; message: string }
  // secret is only known right after the key was created.
  | { kind: 'ready'; createdAt: string | null; secret?: string };

function describe(cause: unknown) {
  return cause instanceof Error ? cause.message : 'The request failed.';
}

/** Manages the key with which CI can request a refresh. */
export function ApiKeyDialog({ onClose }: { onClose: () => void }) {
  const [state, setState] = useState<State>({ kind: 'loading' });
  const [revision, setRevision] = useState(0);
  const [sending, setSending] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [copied, setCopied] = useState<string | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    getApiKey(controller.signal)
      .then(({ createdAt }) => {
        if (!controller.signal.aborted) setState({ kind: 'ready', createdAt });
      })
      .catch((cause: unknown) => {
        if (!controller.signal.aborted) setState({ kind: 'failed', message: describe(cause) });
      });
    return () => {
      controller.abort();
    };
  }, [revision]);

  async function change(request: () => Promise<State>) {
    setSending(true);
    setError(null);
    setCopied(null);
    try {
      setState(await request());
    } catch (cause) {
      setError(describe(cause));
    }
    setSending(false);
  }

  const create = () =>
    change(async () => {
      const { key, createdAt } = await createApiKey();
      return { kind: 'ready', createdAt, secret: key };
    });

  const revoke = () =>
    change(async () => {
      await revokeApiKey();
      return { kind: 'ready', createdAt: null };
    });

  async function copy(secret: string) {
    try {
      await navigator.clipboard.writeText(secret);
      setCopied('Copied.');
    } catch {
      // Browsers only allow this on secure pages.
      setCopied('Copying failed. Select the key and copy it yourself.');
    }
  }

  const exists = state.kind === 'ready' && state.createdAt !== null;

  return (
    <Dialog title="API key" onClose={onClose} wide>
      <p>
        With this key, CI can deploy a branch as soon as its image is pushed, without waiting for
        the next check:
      </p>
      <pre className="wrap">
        {`curl -fsS -X POST -G -H "X-API-Key: $BRANCHVERSE_API_KEY" \\
  --data-urlencode "branch=$BRANCH" ${window.location.origin}/api/hooks/refresh`}
      </pre>

      {state.kind === 'loading' && <p role="status">Loading…</p>}
      {state.kind === 'failed' && <p role="alert">{state.message}</p>}
      {state.kind === 'ready' &&
        (state.secret ? (
          <div className="secret">
            <label>
              New API key
              <input
                readOnly
                value={state.secret}
                onFocus={(event) => {
                  event.target.select();
                }}
              />
            </label>
            <button type="button" onClick={() => void copy(state.secret ?? '')}>
              Copy
            </button>
            <p role="status">{copied ?? 'Copy the key now. It is not shown again.'}</p>
          </div>
        ) : state.createdAt ? (
          <p>
            A key was created <RelativeTime value={state.createdAt} />.
          </p>
        ) : (
          <p>There is no key yet.</p>
        ))}
      {exists && <p>Replacing or revoking the key stops the current one from working.</p>}
      {error && <p role="alert">{error}</p>}

      <div className="actions">
        {state.kind === 'failed' && (
          <button
            type="button"
            onClick={() => {
              setState({ kind: 'loading' });
              setRevision((value) => value + 1);
            }}
          >
            Try again
          </button>
        )}
        {state.kind === 'ready' && (
          <button type="button" disabled={sending} onClick={() => void create()}>
            {exists ? 'Replace key' : 'Generate key'}
          </button>
        )}
        {exists && (
          <button type="button" className="danger" disabled={sending} onClick={() => void revoke()}>
            Revoke key
          </button>
        )}
        <button type="button" onClick={onClose}>
          Close
        </button>
      </div>
    </Dialog>
  );
}
