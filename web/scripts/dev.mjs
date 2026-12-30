import { spawn } from 'node:child_process';
const children = [spawn('../bin/backupctl', ['web', '--no-open'], { stdio: 'inherit' }), spawn('node', ['node_modules/vite/bin/vite.js'], { stdio: 'inherit' })];
for (const signal of ['SIGINT', 'SIGTERM']) process.on(signal, () => { for (const child of children) child.kill(signal); });
for (const child of children) child.on('exit', code => { if (code) { for (const sibling of children) sibling.kill(); process.exitCode = code; } });
