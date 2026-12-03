// Downloads the prebuilt gula binary for this OS/arch from the GitHub release matching this package version.
// Node built-ins only. Verifies the SHA-256 from checksums.txt.
'use strict';
const https = require('https');
const fs = require('fs');
const path = require('path');
const crypto = require('crypto');
const { spawnSync } = require('child_process');

const REPO = 'thatDelta/gula';
const version = require('./package.json').version;
const vendor = path.join(__dirname, 'vendor');
const exe = process.platform === 'win32' ? 'gula.exe' : 'gula';
const target = path.join(vendor, exe);

fs.mkdirSync(vendor, { recursive: true });

// Termux (Android): Go's prebuilt linux binaries can't resolve DNS there, so build natively with Go.
if (process.platform === 'android') {
  const r = spawnSync('go', ['install', `github.com/${REPO}@v${version}`], {
    stdio: 'inherit',
    env: { ...process.env, GOBIN: vendor },
  });
  if (r.status !== 0) {
    console.error('\nTermux needs Go to build gula. Run:  pkg install golang   then reinstall.');
    process.exit(1);
  }
  process.exit(0);
}

const osName = { linux: 'linux', darwin: 'darwin', win32: 'windows' }[process.platform];
const arch = { x64: 'amd64', arm64: 'arm64' }[process.arch];
if (!osName || !arch) {
  console.error(`Unsupported platform ${process.platform}/${process.arch}. Build from source: go install github.com/${REPO}@latest`);
  process.exit(1);
}
const asset = `gula_${osName}_${arch}${osName === 'windows' ? '.exe' : ''}`;
const base = `https://github.com/${REPO}/releases/download/v${version}`;

function getOnce(url, redirects = 5) {
  return new Promise((resolve, reject) => {
    const req = https.get(url, { headers: { 'User-Agent': 'gula-installer' } }, (res) => {
      if (res.statusCode >= 300 && res.statusCode < 400 && res.headers.location && redirects > 0) {
        res.resume();
        return resolve(getOnce(res.headers.location, redirects - 1));
      }
      if (res.statusCode !== 200) {
        res.resume();
        return reject(new Error(`HTTP ${res.statusCode} for ${url}`));
      }
      const chunks = [];
      res.on('data', (c) => chunks.push(c));
      res.on('end', () => resolve(Buffer.concat(chunks)));
      res.on('error', reject);
    });
    req.setTimeout(30000, () => req.destroy(new Error('timeout')));
    req.on('error', reject);
  });
}

// Retry on flaky networks (campus wifi, mobile data): resets and timeouts are common.
async function get(url) {
  let last;
  for (let i = 1; i <= 4; i++) {
    try {
      return await getOnce(url);
    } catch (e) {
      last = e;
      if (/HTTP 404/.test(e.message)) break;
      await new Promise((r) => setTimeout(r, i * 1000));
    }
  }
  throw last;
}

(async () => {
  // one connection at a time: concurrent downloads were reset on some networks
  const sums = await get(`${base}/checksums.txt`);
  const bin = await get(`${base}/${asset}`);
  const want = sums.toString().split('\n').map((l) => l.trim().split(/\s+/)).find((p) => p[1] === asset);
  const got = crypto.createHash('sha256').update(bin).digest('hex');
  if (!want || want[0] !== got) throw new Error('checksum mismatch, refusing to install');
  fs.writeFileSync(target, bin, { mode: 0o755 });
  console.log(`gula ${version} installed (${asset})`);
})().catch((e) => {
  console.error('gula install failed:', e.message);
  console.error(`Fallback: go install github.com/${REPO}@latest  (or download ${base}/${asset} manually)`);
  process.exit(1);
});
