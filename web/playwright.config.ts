import process from 'node:process';

import { defineConfig, devices } from '@playwright/test';

import { appPort, appUrl, githubPort, githubUrl, paths } from './e2e/fixtures/environment';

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
      command: `node e2e/fixtures/start-server.mjs "${paths.server}" "${paths.data}" "${paths.dockerCalls}"`,
      url: `${appUrl}/healthz`,
      env: {
        BRANCHVERSE_REPOSITORY: 'acme/app',
        BRANCHVERSE_DOMAIN: 'localhost',
        BRANCHVERSE_PUBLIC_SCHEME: 'http',
        BRANCHVERSE_LISTEN_ADDR: `127.0.0.1:${appPort}`,
        BRANCHVERSE_DATA_DIR: paths.data,
        BRANCHVERSE_GITHUB_API_URL: githubUrl,
        BRANCHVERSE_DOCKER_BIN: paths.fakeDocker,
        BRANCHVERSE_CONTAINER: 'none',
        BRANCHVERSE_POLL_INTERVAL: '1s',
      },
      reuseExistingServer: false,
      gracefulShutdown: { signal: 'SIGTERM', timeout: 10_000 },
    },
  ],
});
