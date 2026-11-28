import { requestAction } from '../../api/client';
import { Dialog } from '../../components/Dialog';
import { useAction } from '../../components/useRequest';

interface DeleteDialogProps {
  name: string;
  onClose: () => void;
  onRequested: () => void;
}

export function DeleteDialog({ name, onClose, onRequested }: DeleteDialogProps) {
  const deletion = useAction();

  const confirm = () =>
    deletion.run(async () => {
      await requestAction(name, 'delete');
      onRequested();
    });

  return (
    <Dialog title={`Delete ${name}?`} onClose={onClose}>
      <p>
        This permanently deletes the containers, databases and files of this preview. If its branch
        or pull request still exists, the next check creates it again from scratch.
      </p>
      {deletion.error && <p role="alert">{deletion.error}</p>}
      <div className="actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className="danger"
          disabled={deletion.running}
          onClick={() => void confirm()}
        >
          {deletion.running ? 'Requesting…' : 'Delete preview'}
        </button>
      </div>
    </Dialog>
  );
}
