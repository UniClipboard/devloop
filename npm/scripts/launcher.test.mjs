import assert from 'node:assert/strict';
import path from 'node:path';
import test from 'node:test';
import { createRequire } from 'node:module';

const require = createRequire(import.meta.url);
const launcher = require('../devloop/lib/launcher.js');

test('maps all six supported platforms and rejects unsupported targets', () => {
  const cases = [
    ['darwin', 'arm64', '@uniclipboard/devloop-darwin-arm64', ''],
    ['darwin', 'x64', '@uniclipboard/devloop-darwin-x64', ''],
    ['linux', 'arm64', '@uniclipboard/devloop-linux-arm64', ''],
    ['linux', 'x64', '@uniclipboard/devloop-linux-x64', ''],
    ['win32', 'arm64', '@uniclipboard/devloop-win32-arm64', '.exe'],
    ['win32', 'x64', '@uniclipboard/devloop-win32-x64', '.exe'],
  ];
  for (const [platform, arch, pkg, ext] of cases) {
    assert.deepEqual(launcher.getPlatformTarget(platform, arch), { pkg, ext });
  }
  assert.equal(launcher.getPlatformTarget('freebsd', 'x64'), null);
  assert.equal(launcher.getPlatformTarget('linux', 'ia32'), null);
});

test('resolveBinary resolves matching pair on unix and windows', () => {
  const unixDir = '/fake/node_modules/@uniclipboard/devloop-darwin-arm64';
  const existingUnix = new Set([
    path.join(unixDir, 'bin', 'devloop'),
    path.join(unixDir, 'bin', 'devloopd'),
  ]);
  const unixPath = launcher.resolveBinary('devloop', {
    platform: 'darwin',
    arch: 'arm64',
    requireResolve: (id) => {
      assert.equal(id, '@uniclipboard/devloop-darwin-arm64/package.json');
      return path.join(unixDir, 'package.json');
    },
    existsSync: (p) => existingUnix.has(p),
  });
  assert.equal(unixPath, path.join(unixDir, 'bin', 'devloop'));

  const winDir = '/fake/node_modules/@uniclipboard/devloop-win32-x64';
  const existingWin = new Set([
    path.join(winDir, 'bin', 'devloop.exe'),
    path.join(winDir, 'bin', 'devloopd.exe'),
  ]);
  const winPath = launcher.resolveBinary('devloopd', {
    platform: 'win32',
    arch: 'x64',
    requireResolve: (id) => {
      assert.equal(id, '@uniclipboard/devloop-win32-x64/package.json');
      return path.join(winDir, 'package.json');
    },
    existsSync: (p) => existingWin.has(p),
  });
  assert.equal(winPath, path.join(winDir, 'bin', 'devloopd.exe'));
});

test('resolveBinary fails clearly on invalid tool, unsupported platform, missing package, or missing sibling', () => {
  assert.throws(() => launcher.resolveBinary('other'), /Unsupported DevLoop binary/);

  assert.throws(
    () => launcher.resolveBinary('devloop', { platform: 'sunos', arch: 'x64' }),
    /Unsupported platform sunos\/x64/
  );

  assert.throws(
    () =>
      launcher.resolveBinary('devloop', {
        platform: 'linux',
        arch: 'x64',
        requireResolve: () => {
          throw new Error('Cannot find module');
        },
      }),
    /Missing platform package @uniclipboard\/devloop-linux-x64/
  );

  const linuxDir = '/fake/node_modules/@uniclipboard/devloop-linux-x64';
  assert.throws(
    () =>
      launcher.resolveBinary('devloop', {
        platform: 'linux',
        arch: 'x64',
        requireResolve: () => path.join(linuxDir, 'package.json'),
        existsSync: (p) => p === path.join(linuxDir, 'bin', 'devloop'),
      }),
    /Expected matching sibling binary devloopd/
  );
});
