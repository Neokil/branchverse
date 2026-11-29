// A stand-in for the parts of the GitHub API that Branchverse uses, for browser
// and container tests. Its repository is "acme/app".
//
//   PORT=4180 STATE=state.json node server.mjs
//
// GET and PUT /_state read and replace the repository state while it runs.
import { readFileSync } from 'node:fs';
import { createServer } from 'node:http';
import process from 'node:process';

const port = Number(process.env.PORT ?? 4180);
const host = process.env.HOST ?? '127.0.0.1';

/**
 * @typedef {object} State
 * @property {{number: number, title: string, branch: string, sha: string, fork?: boolean}[]} pulls
 * @property {{tag: string, sha: string} | null} release
 * @property {string} edge        commit of the default branch
 * @property {Record<string, string>} [branches]  commits of further branches
 * @property {string} compose     Compose file of every commit
 * @property {Record<string, string>} [files]  overrides per commit
 * @property {boolean} [failing]  answer every API request with an error
 */

/** @type {State} */
let state = JSON.parse(readFileSync(process.env.STATE ?? 'state.json', 'utf8'));

const repository = { full_name: 'acme/app', default_branch: 'main' };

function send(response, status, body, type = 'application/json') {
  response.writeHead(status, { 'Content-Type': type });
  response.end(typeof body === 'string' ? body : JSON.stringify(body));
}

function route(url, response) {
  const path = decodeURIComponent(url.pathname);
  if (path === '/repos/acme/app') return send(response, 200, repository);
  if (path === '/repos/acme/app/pulls') {
    return send(
      response,
      200,
      state.pulls.map((pull) => ({
        number: pull.number,
        title: pull.title,
        head: {
          ref: pull.branch,
          sha: pull.sha,
          repo: pull.fork ? { full_name: 'someone/app' } : repository,
        },
        base: { repo: repository },
      })),
    );
  }
  if (path === '/repos/acme/app/releases/latest') {
    return state.release
      ? send(response, 200, { tag_name: state.release.tag })
      : send(response, 404, { message: 'Not Found' });
  }
  if (state.release && path === `/repos/acme/app/commits/tags/${state.release.tag}`) {
    return send(response, 200, state.release.sha, 'text/plain');
  }
  const heads = '/repos/acme/app/commits/heads/';
  if (path.startsWith(heads)) {
    const branch = path.slice(heads.length);
    const commit = branch === 'main' ? state.edge : state.branches?.[branch];
    return commit
      ? send(response, 200, commit, 'text/plain')
      : send(response, 422, { message: `No commit found for SHA: heads/${branch}` });
  }
  if (path === '/repos/acme/app/contents/deploy/compose.branchverse.yml') {
    const content = state.files?.[url.searchParams.get('ref') ?? ''] ?? state.compose;
    return content
      ? send(response, 200, content, 'text/plain')
      : send(response, 404, { message: 'Not Found' });
  }
  return send(response, 404, { message: 'Not Found' });
}

createServer((request, response) => {
  const url = new URL(request.url ?? '/', 'http://localhost');
  if (url.pathname === '/_state') {
    if (request.method !== 'PUT') return send(response, 200, state);
    let body = '';
    request.setEncoding('utf8');
    request.on('data', (chunk) => (body += chunk));
    request.on('end', () => {
      state = JSON.parse(body);
      send(response, 200, state);
    });
    return undefined;
  }
  if (state.failing) return send(response, 502, { message: 'GitHub is having a bad day' });
  return route(url, response);
}).listen(port, host);
