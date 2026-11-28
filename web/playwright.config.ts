import process from 'node:process';

import { defineConfig, devices } from '@playwright/test';

import { appPort, appUrl, githubPort, githubUrl, paths } from './e2e/fixtures/environment';

/** The configuration file of the server under test. */
const settings = Buffer.from(
  JSON.stringify({
    repository: 'acme/app',
    image: 'registry.test/acme/app',
    domain: 'localhost',
    public_scheme: 'http',
    persistent_branches: ['latest', 'edge', 'staging', 'retired'],
    listen_address: `127.0.0.1:${appPort}`,
    data_dir: paths.data,
    github_api_url: githubUrl,
    docker_bin: paths.fakeDocker,
    container: 'none',
    poll_interval: '1s',
  }),
).toString('base64');

export default defineConfig({
  testDir: 'e2e',
  // The tests share one server and change its repository.
  workers: 1,
  // Changes arrive after a sync (1 s) and the next poll of the page (5 s).
  expect: { timeout: 15_000 },
  forbidOnly: Boolean(process.env.CI),
  retries: 0,
  reporter: process.env.CI ? [['list'], ['html', { open: 'never' }]] : 'list',
  use: { baseURL: appUrl, trace: 'retain-on-failure' },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
  webServer: [
    {
      command: `node "${paths.fakeGithub}"`,
      url: `${githubUrl}/_state`,
      env: { PORT: String(githubPort), STATE: paths.state },
      reuseExistingServer: false,
    },
    {
      command: `node e2e/fixtures/start-server.mjs "${paths.server}" "${paths.data}" "${paths.dockerCalls}" ${settings}`,
      url: `${appUrl}/healthz`,
      reuseExistingServer: false,
      gracefulShutdown: { signal: 'SIGTERM', timeout: 10_000 },
    },
  ],
});
