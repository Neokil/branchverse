// Starts Branchverse with empty data for the browser tests.
import { spawn } from 'node:child_process';
import { rmSync } from 'node:fs';
import process from 'node:process';

const [binary, dataDir, dockerCalls] = process.argv.slice(2);
rmSync(dataDir, { recursive: true, force: true });
rmSync(dockerCalls, { force: true });

const server = spawn(binary, ['serve'], { stdio: 'inherit' });
server.on('exit', (code) => process.exit(code ?? 1));
for (const signal of ['SIGINT', 'SIGTERM']) {
  process.on(signal, () => server.kill(signal));
}
