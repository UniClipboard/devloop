'use strict';

const fs = require('node:fs');
const path = require('node:path');
const { spawn } = require('node:child_process');

const VALID_TOOLS = new Set(['devloop', 'devloopd']);

const PLATFORM_PACKAGES = Object.freeze({
  'darwin:arm64': { pkg: '@uniclipboard/devloop-darwin-arm64', ext: '' },
  'darwin:x64': { pkg: '@uniclipboard/devloop-darwin-x64', ext: '' },
  'linux:arm64': { pkg: '@uniclipboard/devloop-linux-arm64', ext: '' },
  'linux:x64': { pkg: '@uniclipboard/devloop-linux-x64', ext: '' },
  'win32:arm64': { pkg: '@uniclipboard/devloop-win32-arm64', ext: '.exe' },
  'win32:x64': { pkg: '@uniclipboard/devloop-win32-x64', ext: '.exe' },
});

function supportedTargets() {
  return Object.keys(PLATFORM_PACKAGES);
}

function getPlatformTarget(platform = process.platform, arch = process.arch) {
  const key = `${platform}:${arch}`;
  return PLATFORM_PACKAGES[key] || null;
}

function resolveBinary(tool, opts = {}) {
  if (!VALID_TOOLS.has(tool)) {
    throw new Error(`Unsupported DevLoop binary "${tool}". Expected one of: devloop, devloopd.`);
  }

  const platform = opts.platform || process.platform;
  const arch = opts.arch || process.arch;
  const requireResolve = opts.requireResolve || require.resolve;
  const existsSync = opts.existsSync || fs.existsSync;

  const target = getPlatformTarget(platform, arch);
  if (!target) {
    throw new Error(
      `Unsupported platform ${platform}/${arch} for @uniclipboard/devloop.\n` +
      `Supported targets: ${supportedTargets().join(', ')}.\n` +
      `To build from source with Go instead, run:\n` +
      `  go install github.com/UniClipboard/devloop/cmd/devloop@latest\n` +
      `  go install github.com/UniClipboard/devloop/cmd/devloopd@latest`
    );
  }

  let pkgJsonPath;
  try {
    pkgJsonPath = requireResolve(`${target.pkg}/package.json`);
  } catch (err) {
    throw new Error(
      `Missing platform package ${target.pkg} for ${platform}/${arch}.\n` +
      `Ensure optional dependencies are enabled (do not pass --no-optional / --omit=optional) and reinstall @uniclipboard/devloop.\n` +
      `Original resolution error: ${err && err.message ? err.message : String(err)}`
    );
  }

  const binDir = path.join(path.dirname(pkgJsonPath), 'bin');
  const binPath = path.join(binDir, `${tool}${target.ext}`);
  if (!existsSync(binPath)) {
    throw new Error(
      `Expected native binary not found at ${binPath}.\n` +
      `Try reinstalling @uniclipboard/devloop so ${target.pkg} is unpacked intact.`
    );
  }

  const siblingTool = tool === 'devloop' ? 'devloopd' : 'devloop';
  const siblingPath = path.join(binDir, `${siblingTool}${target.ext}`);
  if (!existsSync(siblingPath)) {
    throw new Error(
      `Expected matching sibling binary ${siblingTool}${target.ext} not found alongside ${binPath}.\n` +
      `devloop and devloopd must come from the same installation. Reinstall @uniclipboard/devloop.`
    );
  }

  return binPath;
}

function run(tool, args = process.argv.slice(2)) {
  let binPath;
  try {
    binPath = resolveBinary(tool);
  } catch (err) {
    process.stderr.write(`${err.message}\n`);
    process.exit(1);
  }

  const child = spawn(binPath, args, {
    stdio: 'inherit',
    windowsHide: false,
  });

  const forwardSignal = (sig) => {
    if (!child.killed) {
      try {
        child.kill(sig);
      } catch {
        // Child may have already exited.
      }
    }
  };

  if (process.platform !== 'win32') {
    // In an interactive TTY, Ctrl+C delivers SIGINT to the whole foreground
    // process group. Avoid sending a second SIGINT that could abort Go's
    // graceful shutdown handler.
    process.on('SIGINT', () => {
      if (!process.stdin.isTTY) {
        forwardSignal('SIGINT');
      }
    });
    process.on('SIGTERM', () => forwardSignal('SIGTERM'));
    process.on('SIGHUP', () => forwardSignal('SIGHUP'));
  }

  child.on('error', (err) => {
    process.stderr.write(`Failed to execute ${binPath}: ${err.message}\n`);
    process.exit(1);
  });

  child.on('exit', (code, signal) => {
    if (signal) {
      process.kill(process.pid, signal);
      return;
    }
    process.exit(code === null ? 1 : code);
  });
}

module.exports = {
  PLATFORM_PACKAGES,
  getPlatformTarget,
  resolveBinary,
  run,
  supportedTargets,
};
