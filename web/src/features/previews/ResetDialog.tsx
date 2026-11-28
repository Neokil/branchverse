import { useState } from 'react';

import { resetPreview } from '../../api/client';
import { Dialog } from '../../components/Dialog';

interface ResetDialogProps {
  name: string;
  onClose: () => void;
  onRequested: () => void;
}

export function ResetDialog({ name, onClose, onRequested }: ResetDialogProps) {
  const [sending, setSending] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function confirm() {
    setSending(true);
    setError(null);
    try {
      await resetPreview(name);
      onRequested();
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : 'The reset failed.');
      setSending(false);
    }
  }

  return (
    <Dialog title={`Reset data of ${name}?`} onClose={onClose}>
      <p>
        This permanently deletes the databases and files of this preview. It is then started again
        from empty.
      </p>
      {error && <p role="alert">{error}</p>}
      <div className="actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button type="button" className="danger" disabled={sending} onClick={() => void confirm()}>
          {sending ? 'Requesting…' : 'Delete data and redeploy'}
        </button>
      </div>
    </Dialog>
  );
}
