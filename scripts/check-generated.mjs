// Fails if generated files differ from what is staged or committed. Run it
// after the generators.
import { execFileSync } from 'node:child_process';
import { resolve } from 'node:path';
import process from 'node:process';

const generated = [
  'internal/preview/storage/db',
  'web/src/api/schema.ts',
  'THIRD_PARTY_NOTICES.md',
];

const status = execFileSync(
  'git',
  ['status', '--porcelain', '--untracked-files=all', '--', ...generated],
  { cwd: resolve(import.meta.dirname, '..'), encoding: 'utf8' },
);
// The second column describes changes that are not staged.
const stale = status.split('\n').filter((line) => line !== '' && line[1] !== ' ');

if (stale.length > 0) {
  console.error(`Generated files are out of date. Commit the result of "make generate":`);
  console.error(stale.join('\n'));
  process.exit(1);
}
