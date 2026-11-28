import { resetPreview } from '../../api/client';
import { Dialog } from '../../components/Dialog';
import { useAction } from '../../components/useRequest';

interface ResetDialogProps {
  name: string;
  onClose: () => void;
  onRequested: () => void;
}

export function ResetDialog({ name, onClose, onRequested }: ResetDialogProps) {
  const reset = useAction();

  const confirm = () =>
    reset.run(async () => {
      await resetPreview(name);
      onRequested();
    });

  return (
    <Dialog title={`Reset data of ${name}?`} onClose={onClose}>
      <p>
        This permanently deletes the databases and files of this preview. It is then started again
        from empty.
      </p>
      {reset.error && <p role="alert">{reset.error}</p>}
      <div className="actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className="danger"
          disabled={reset.running}
          onClick={() => void confirm()}
        >
          {reset.running ? 'Requesting…' : 'Delete data and redeploy'}
        </button>
      </div>
    </Dialog>
  );
}
