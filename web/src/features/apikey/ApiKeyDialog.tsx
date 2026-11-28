import { useState } from 'react';

import { createApiKey, getApiKey, revokeApiKey } from '../../api/client';
import { Dialog } from '../../components/Dialog';
import { RelativeTime } from '../../components/RelativeTime';
import { useAction, useLoad } from '../../components/useRequest';

/** Manages the key with which CI can request a refresh. */
export function ApiKeyDialog({ onClose }: { onClose: () => void }) {
  const { state, reload, replace } = useLoad(getApiKey);
  const change = useAction();
  // Only known right after the key was created.
  const [secret, setSecret] = useState<string | null>(null);
  const createdAt = state.status === 'ready' ? state.data.createdAt : null;

  const create = () =>
    change.run(async () => {
      const created = await createApiKey();
      replace({ createdAt: created.createdAt });
      setSecret(created.key);
    });

  const revoke = () =>
    change.run(async () => {
      await revokeApiKey();
      replace({ createdAt: null });
      setSecret(null);
    });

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

      {state.status === 'loading' && <p role="status">Loading…</p>}
      {state.status === 'failed' && <p role="alert">{state.error}</p>}
      {secret ? (
        <NewKey key={secret} secret={secret} />
      ) : (
        state.status === 'ready' &&
        (createdAt ? (
          <p>
            A key was created <RelativeTime value={createdAt} />.
          </p>
        ) : (
          <p>There is no key yet.</p>
        ))
      )}
      {createdAt && <p>Replacing or revoking the key stops the current one from working.</p>}
      {change.error && <p role="alert">{change.error}</p>}

      <div className="actions">
        {state.status === 'failed' && (
          <button type="button" onClick={reload}>
            Try again
          </button>
        )}
        {state.status === 'ready' && (
          <button type="button" disabled={change.running} onClick={() => void create()}>
            {createdAt ? 'Replace key' : 'Generate key'}
          </button>
        )}
        {createdAt && (
          <button
            type="button"
            className="danger"
            disabled={change.running}
            onClick={() => void revoke()}
          >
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

function NewKey({ secret }: { secret: string }) {
  const [copied, setCopied] = useState<string | null>(null);

  async function copy() {
    try {
      await navigator.clipboard.writeText(secret);
      setCopied('Copied.');
    } catch {
      // Browsers only allow this on secure pages.
      setCopied('Copying failed. Select the key and copy it yourself.');
    }
  }

  return (
    <div className="secret">
      <label>
        New API key
        <input
          readOnly
          value={secret}
          onFocus={(event) => {
            event.target.select();
          }}
        />
      </label>
      <button type="button" onClick={() => void copy()}>
        Copy
      </button>
      <p role="status">{copied ?? 'Copy the key now. It is not shown again.'}</p>
    </div>
  );
}
