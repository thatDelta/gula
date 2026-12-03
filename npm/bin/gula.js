#!/usr/bin/env node
'use strict';
const path = require('path');
const { spawnSync } = require('child_process');
const exe = process.platform === 'win32' ? 'gula.exe' : 'gula';
const r = spawnSync(path.join(__dirname, '..', 'vendor', exe), process.argv.slice(2), { stdio: 'inherit' });
if (r.error) {
  console.error('gula binary missing; reinstall with: npm install -g gula-tui');
  process.exit(1);
}
process.exit(r.status === null ? 1 : r.status);
