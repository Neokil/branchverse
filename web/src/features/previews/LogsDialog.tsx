import { useEffect, useState } from 'react';

import { getLogs } from '../../api/client';
import { Dialog } from '../../components/Dialog';

type State =
  { kind: 'loading' } | { kind: 'ready'; logs: string } | { kind: 'error'; message: string };

export function LogsDialog({ name, onClose }: { name: string; onClose: () => void }) {
  const [state, setState] = useState<State>({ kind: 'loading' });
  const [revision, setRevision] = useState(0);

  useEffect(() => {
    const controller = new AbortController();
    getLogs(name, controller.signal)
      .then((logs) => {
        if (!controller.signal.aborted) setState({ kind: 'ready', logs });
      })
      .catch((cause: unknown) => {
        if (controller.signal.aborted) return;
        const message = cause instanceof Error ? cause.message : 'Loading failed.';
        setState({ kind: 'error', message });
      });
    return () => {
      controller.abort();
    };
  }, [name, revision]);

  return (
    <Dialog title={`Logs of ${name}`} onClose={onClose} wide>
      {state.kind === 'loading' && <p role="status">Loading logs…</p>}
      {state.kind === 'error' && <p role="alert">{state.message}</p>}
      {state.kind === 'ready' &&
        (state.logs.trim() === '' ? (
          <p>No log output yet.</p>
        ) : (
          // Focusable so that it can be scrolled with the keyboard.
          // eslint-disable-next-line jsx-a11y/no-noninteractive-tabindex
          <pre tabIndex={0} aria-label="Log output">
            {state.logs}
          </pre>
        ))}
      <div className="actions">
        <button
          type="button"
          disabled={state.kind === 'loading'}
          onClick={() => {
            setState({ kind: 'loading' });
            setRevision((value) => value + 1);
          }}
        >
          Reload logs
        </button>
        <button type="button" onClick={onClose}>
          Close
        </button>
      </div>
    </Dialog>
  );
}
