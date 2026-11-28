import { useCallback, useEffect, useState } from 'react';

import { errorText } from '../api/client';

export type Loaded<T> =
  { status: 'loading' } | { status: 'ready'; data: T } | { status: 'failed'; error: string };

/**
 * Loads data when the component appears and again on reload. load must not
 * change between renders unless it should run again.
 */
export function useLoad<T>(load: (signal: AbortSignal) => Promise<T>) {
  const [state, setState] = useState<Loaded<T>>({ status: 'loading' });
  const [revision, setRevision] = useState(0);

  useEffect(() => {
    const controller = new AbortController();
    load(controller.signal)
      .then((data) => {
        if (!controller.signal.aborted) setState({ status: 'ready', data });
      })
      .catch((cause: unknown) => {
        if (!controller.signal.aborted) setState({ status: 'failed', error: errorText(cause) });
      });
    return () => {
      controller.abort();
    };
  }, [load, revision]);

  const reload = useCallback(() => {
    setState({ status: 'loading' });
    setRevision((value) => value + 1);
  }, []);

  /** Shows data that a change has returned. */
  const replace = useCallback((data: T) => {
    setState({ status: 'ready', data });
  }, []);

  return { state, reload, replace };
}

/** Runs a change that the user asked for. */
export function useAction() {
  const [running, setRunning] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function run(action: () => Promise<void>) {
    setRunning(true);
    setError(null);
    try {
      await action();
    } catch (cause) {
      setError(errorText(cause));
    }
    setRunning(false);
  }

  return { running, error, run };
}
