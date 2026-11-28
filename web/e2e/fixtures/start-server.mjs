// Starts Branchverse with empty data for the browser tests.
import { Buffer } from 'node:buffer';
import { spawn } from 'node:child_process';
import { mkdirSync, rmSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import process from 'node:process';

const [binary, dataDir, dockerCalls, settings] = process.argv.slice(2);
rmSync(dataDir, { recursive: true, force: true });
rmSync(dockerCalls, { force: true });

// JSON is valid YAML, so the settings can be written as they are.
mkdirSync(dataDir, { recursive: true });
const config = join(dataDir, 'config.yaml');
writeFileSync(config, Buffer.from(settings, 'base64'));

const server = spawn(binary, ['--config', config], { stdio: 'inherit' });
server.on('exit', (code) => process.exit(code ?? 1));
for (const signal of ['SIGINT', 'SIGTERM']) {
  process.on(signal, () => server.kill(signal));
}
