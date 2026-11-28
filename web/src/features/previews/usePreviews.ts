import { useCallback, useEffect, useState } from 'react';

import { getOverview, type Overview } from '../../api/client';

export const POLL_INTERVAL_MS = 5_000;

export interface PreviewsState {
  /** The latest successful answer; kept while later requests fail. */
  overview: Overview | null;
  error: string | null;
  refresh: () => void;
}

/** Loads the overview and keeps it current. */
export function usePreviews(interval = POLL_INTERVAL_MS): PreviewsState {
  const [overview, setOverview] = useState<Overview | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [revision, setRevision] = useState(0);

  useEffect(() => {
    const controller = new AbortController();
    let timer: number | undefined;

    // The next request starts after the previous one, so they never overlap.
    async function load() {
      try {
        const next = await getOverview(controller.signal);
        if (controller.signal.aborted) return;
        setOverview(next);
        setError(null);
      } catch (cause) {
        if (controller.signal.aborted) return;
        setError(cause instanceof Error ? cause.message : 'Loading failed.');
      }
      timer = window.setTimeout(() => void load(), interval);
    }
    void load();

    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [interval, revision]);

  const refresh = useCallback(() => {
    setRevision((value) => value + 1);
  }, []);

  return { overview, error, refresh };
}
