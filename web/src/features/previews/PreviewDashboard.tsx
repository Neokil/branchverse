import { useState } from 'react';

import { RelativeTime } from '../../components/RelativeTime';
import { ApiKeyDialog } from '../apikey/ApiKeyDialog';
import { DeleteDialog } from './DeleteDialog';
import { LogsDialog } from './LogsDialog';
import { PreviewCard } from './PreviewCard';
import { usePreviews } from './usePreviews';

type Selection = { dialog: 'logs' | 'delete'; name: string } | { dialog: 'apiKey' } | null;

export function PreviewDashboard({ pollInterval }: { pollInterval?: number }) {
  const { overview, error, refresh } = usePreviews(pollInterval);
  const [selection, setSelection] = useState<Selection>(null);
  const close = () => {
    setSelection(null);
  };

  return (
    <main>
      <header className="page-header">
        <div>
          <h1>Branchverse</h1>
          {overview && (
            <p className="subtitle">
              Previews of <a href={overview.repositoryUrl}>{overview.repository}</a>
              {overview.sync.lastSuccessAt && (
                <>
                  {' '}
                  · synced <RelativeTime value={overview.sync.lastSuccessAt} />
                </>
              )}
            </p>
          )}
        </div>
        <button
          type="button"
          onClick={() => {
            setSelection({ dialog: 'apiKey' });
          }}
        >
          API key
        </button>
      </header>

      {error && (
        <div className="banner" role="alert">
          <p>
            {error}
            {overview && ' The list below may be out of date.'}
          </p>
          <button type="button" onClick={refresh}>
            Try again
          </button>
        </div>
      )}

      {overview?.sync.error && (
        <div className="banner" role="alert">
          <p>
            The repository cannot be read, so previews are not being updated: {overview.sync.error}
          </p>
        </div>
      )}

      {!overview && !error && <p role="status">Loading previews…</p>}

      {overview && overview.previews.length === 0 && (
        <p role="status">
          No previews yet. They appear once the repository has been read for the first time.
        </p>
      )}

      {overview && overview.previews.length > 0 && (
        <ul className="previews" aria-label="Previews">
          {overview.previews.map((preview) => (
            <PreviewCard
              key={preview.name}
              preview={preview}
              onShowLogs={() => {
                setSelection({ dialog: 'logs', name: preview.name });
              }}
              onDelete={() => {
                setSelection({ dialog: 'delete', name: preview.name });
              }}
              onChanged={refresh}
            />
          ))}
        </ul>
      )}

      {selection?.dialog === 'apiKey' && <ApiKeyDialog onClose={close} />}
      {selection?.dialog === 'logs' && <LogsDialog name={selection.name} onClose={close} />}
      {selection?.dialog === 'delete' && (
        <DeleteDialog
          name={selection.name}
          onClose={close}
          onRequested={() => {
            close();
            refresh();
          }}
        />
      )}
    </main>
  );
}
