import { useCallback } from 'react';

import { getLogs } from '../../api/client';
import { Dialog } from '../../components/Dialog';
import { useLoad } from '../../components/useRequest';

export function LogsDialog({ name, onClose }: { name: string; onClose: () => void }) {
  const load = useCallback((signal: AbortSignal) => getLogs(name, signal), [name]);
  const { state, reload } = useLoad(load);

  return (
    <Dialog title={`Logs of ${name}`} onClose={onClose} wide>
      {state.status === 'loading' && <p role="status">Loading logs…</p>}
      {state.status === 'failed' && <p role="alert">{state.error}</p>}
      {state.status === 'ready' &&
        (state.data.trim() === '' ? (
          <p>No log output yet.</p>
        ) : (
          // Focusable so that it can be scrolled with the keyboard.
          // eslint-disable-next-line jsx-a11y/no-noninteractive-tabindex
          <pre tabIndex={0} aria-label="Log output">
            {state.data}
          </pre>
        ))}
      <div className="actions">
        <button type="button" disabled={state.status === 'loading'} onClick={reload}>
          Reload logs
        </button>
        <button type="button" onClick={onClose}>
          Close
        </button>
      </div>
    </Dialog>
  );
}
