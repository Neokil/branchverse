import { requestAction, type Preview, type PreviewAction } from '../../api/client';
import { useAction } from '../../components/useRequest';

interface PreviewActionsProps {
  preview: Preview;
  onShowLogs: () => void;
  onDelete: () => void;
  /** Called after an action was accepted. */
  onChanged: () => void;
}

/** The buttons of one preview. Deleting asks for confirmation first. */
export function PreviewActions({ preview, onShowLogs, onDelete, onChanged }: PreviewActionsProps) {
  const { name, requested, status } = preview;
  const action = useAction();
  const stopped = requested === 'stop';
  const leaving = status === 'removing' || requested === 'delete';
  const toggle = stopped ? 'Start' : 'Stop';

  const request = (wanted: PreviewAction) =>
    action.run(async () => {
      await requestAction(name, wanted);
      onChanged();
    });

  return (
    <>
      {action.error && (
        <p className="message" role="alert">
          {action.error}
        </p>
      )}
      <div className="actions">
        <button type="button" onClick={onShowLogs} aria-label={`Logs of ${name}`}>
          Logs
        </button>
        {/* One button for both, so that it keeps the focus when it changes. */}
        <button
          type="button"
          disabled={leaving || action.running}
          onClick={() => void request(stopped ? 'start' : 'stop')}
          aria-label={`${toggle} ${name}`}
        >
          {toggle}
        </button>
        {!stopped && (
          <button
            type="button"
            disabled={leaving || action.running || requested === 'restart'}
            onClick={() => void request('restart')}
            aria-label={`Restart ${name}`}
          >
            Restart
          </button>
        )}
        <button
          type="button"
          className="danger"
          onClick={onDelete}
          disabled={leaving}
          aria-label={`Delete ${name}`}
        >
          Delete
        </button>
      </div>
    </>
  );
}
