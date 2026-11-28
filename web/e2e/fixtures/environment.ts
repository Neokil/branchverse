// Shared settings of the browser tests.
import { resolve } from 'node:path';
import process from 'node:process';

const repositoryRoot = resolve(import.meta.dirname, '../../..');
const suffix = process.platform === 'win32' ? '.exe' : '';

export const appPort = 4173;
export const githubPort = 4180;
export const appUrl = `http://localhost:${appPort}`;
export const githubUrl = `http://127.0.0.1:${githubPort}`;

export const paths = {
  server: resolve(repositoryRoot, `bin/branchverse${suffix}`),
  fakeDocker: resolve(repositoryRoot, `bin/fakedocker${suffix}`),
  dockerCalls: resolve(repositoryRoot, 'bin/calls.log'),
  fakeGithub: resolve(repositoryRoot, 'tests/fakegithub/server.mjs'),
  state: resolve(import.meta.dirname, 'state.json'),
  data: resolve(repositoryRoot, 'tmp/e2e-data'),
};
