import type { Preview, PreviewStatus } from '../../api/client';
import { RelativeTime } from '../../components/RelativeTime';
import { PreviewActions } from './PreviewActions';

const kindLabels: Record<Preview['kind'], string> = {
  latest: 'Latest release',
  edge: 'Default branch',
  branch: 'Persistent branch',
  pull_request: 'Pull request',
};

const statusLabels: Record<PreviewStatus, string> = {
  pending: 'Pending',
  deploying: 'Deploying',
  running: 'Running',
  waiting: 'Waiting',
  failed: 'Failed',
  stopped: 'Stopped',
  removing: 'Removing',
};

/** What a user asked for that has not happened yet. */
function pendingMessage({ requested, status }: Preview) {
  if (requested === 'restart') return 'A restart is pending.';
  if (requested === 'stop' && status !== 'stopped') return 'Stopping is pending.';
  if (requested === 'delete' && status !== 'removing') return 'Deletion is pending.';
  return null;
}

interface PreviewCardProps {
  preview: Preview;
  onShowLogs: () => void;
  onDelete: () => void;
  /** Called after an action was accepted. */
  onChanged: () => void;
}

export function PreviewCard({ preview, onShowLogs, onDelete, onChanged }: PreviewCardProps) {
  const { name, pullRequest, status } = preview;
  const headingId = `preview-${name}`;
  const pending = pendingMessage(preview);
  return (
    <li>
      <article className="card" aria-labelledby={headingId}>
        <header className="card-header">
          <h2 id={headingId}>{preview.available ? <a href={preview.url}>{name}</a> : name}</h2>
          <span className={`status status-${status}`}>{statusLabels[status]}</span>
        </header>

        <p className="subtitle">
          {pullRequest ? (
            <a href={pullRequest.url}>
              #{pullRequest.number} {pullRequest.title}
            </a>
          ) : (
            kindLabels[preview.kind]
          )}
        </p>

        {preview.message && <p className="message">{preview.message}</p>}
        {pending && <p className="message">{pending}</p>}

        <dl>
          <div>
            <dt>Source</dt>
            <dd>
              {preview.ref || '–'}
              {preview.commit && <code> {preview.commit.slice(0, 7)}</code>}
            </dd>
          </div>
          {preview.imageRevision && (
            <div>
              <dt>Image</dt>
              <dd className={preview.imageOutdated ? 'outdated' : undefined}>
                built from <code>{preview.imageRevision.slice(0, 7)}</code>
                {preview.imageOutdated ? ', not the latest commit' : ', up to date'}
              </dd>
            </div>
          )}
          <div>
            <dt>Last update</dt>
            <dd>{preview.deployedAt ? <RelativeTime value={preview.deployedAt} /> : 'Never'}</dd>
          </div>
        </dl>

        <PreviewActions
          preview={preview}
          onShowLogs={onShowLogs}
          onDelete={onDelete}
          onChanged={onChanged}
        />
      </article>
    </li>
  );
}
