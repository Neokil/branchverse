import type { Preview, PreviewStatus } from '../../api/client';
import { RelativeTime } from '../../components/RelativeTime';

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
  removing: 'Removing',
};

interface PreviewCardProps {
  preview: Preview;
  onShowLogs: () => void;
  onReset: () => void;
}

export function PreviewCard({ preview, onShowLogs, onReset }: PreviewCardProps) {
  const { name, pullRequest, status } = preview;
  const headingId = `preview-${name}`;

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
        {preview.resetPending && <p className="message">A data reset is pending.</p>}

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

        <div className="actions">
          <button type="button" onClick={onShowLogs} aria-label={`Logs of ${name}`}>
            Logs
          </button>
          <button
            type="button"
            className="danger"
            onClick={onReset}
            disabled={status === 'removing' || preview.resetPending}
            aria-label={`Reset data of ${name}`}
          >
            Reset data
          </button>
        </div>
      </article>
    </li>
  );
}
