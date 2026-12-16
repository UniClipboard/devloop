#!/usr/bin/env node
import crypto from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const REPO_ROOT = path.resolve(__dirname, '..', '..');
const MAIN_TEMPLATE_DIR = path.join(REPO_ROOT, 'npm', 'devloop');
const LICENSE_PATH = path.join(REPO_ROOT, 'LICENSE');

const SEMVER_RE =
  /^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$/;

export const ALL_TARGETS = Object.freeze([
  {
    id: 'darwin-arm64',
    goos: 'darwin',
    goarch: 'arm64',
    npmOs: 'darwin',
    npmCpu: 'arm64',
    pkg: '@uniclipboard/devloop-darwin-arm64',
    dirName: 'devloop-darwin-arm64',
    ext: '',
  },
  {
    id: 'darwin-x64',
    goos: 'darwin',
    goarch: 'amd64',
    npmOs: 'darwin',
    npmCpu: 'x64',
    pkg: '@uniclipboard/devloop-darwin-x64',
    dirName: 'devloop-darwin-x64',
    ext: '',
  },
  {
    id: 'linux-arm64',
    goos: 'linux',
    goarch: 'arm64',
    npmOs: 'linux',
    npmCpu: 'arm64',
    pkg: '@uniclipboard/devloop-linux-arm64',
    dirName: 'devloop-linux-arm64',
    ext: '',
  },
  {
    id: 'linux-x64',
    goos: 'linux',
    goarch: 'amd64',
    npmOs: 'linux',
    npmCpu: 'x64',
    pkg: '@uniclipboard/devloop-linux-x64',
    dirName: 'devloop-linux-x64',
    ext: '',
  },
  {
    id: 'win32-arm64',
    goos: 'windows',
    goarch: 'arm64',
    npmOs: 'win32',
    npmCpu: 'arm64',
    pkg: '@uniclipboard/devloop-win32-arm64',
    dirName: 'devloop-win32-arm64',
    ext: '.exe',
  },
  {
    id: 'win32-x64',
    goos: 'windows',
    goarch: 'amd64',
    npmOs: 'win32',
    npmCpu: 'x64',
    pkg: '@uniclipboard/devloop-win32-x64',
    dirName: 'devloop-win32-x64',
    ext: '.exe',
  },
]);

function usage() {
  return [
    'Usage: node npm/scripts/stage.mjs --version <semver> --dist <dir> --out <dir> [options]',
    '',
    'Options:',
    '  --version <semver>    Exact npm semver version (e.g. 0.1.0 or 0.1.0-rc.1)',
    '  --dist <dir>          Directory with Go binaries (devloop-<os>-<arch>, devloopd-<os>-<arch>)',
    '  --out <dir>           Output staging directory for npm packages',
    '  --targets <csv>       Comma-separated subset of target IDs (default: all 6)',
    '  --verify-checksums    Verify every staged binary against <dist>/SHA256SUMS',
    '  --commit <sha>        Optional source commit SHA recorded in manifest.json',
  ].join('\n');
}

function parseArgs(argv) {
  const opts = {
    version: '',
    dist: '',
    out: '',
    targets: '',
    verifyChecksums: false,
    commit: '',
  };
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    const next = () => {
      if (i + 1 >= argv.length) {
        throw new Error(`Missing value for ${arg}`);
      }
      i += 1;
      return argv[i];
    };
    switch (arg) {
      case '--help':
      case '-h':
        process.stdout.write(`${usage()}\n`);
        process.exit(0);
      case '--version':
        opts.version = next();
        break;
      case '--dist':
        opts.dist = next();
        break;
      case '--out':
        opts.out = next();
        break;
      case '--targets':
        opts.targets = next();
        break;
      case '--verify-checksums':
        opts.verifyChecksums = true;
        break;
      case '--commit':
        opts.commit = next();
        break;
      default:
        throw new Error(`Unknown option: ${arg}`);
    }
  }
  return opts;
}

function sha256File(filePath) {
  const hash = crypto.createHash('sha256');
  hash.update(fs.readFileSync(filePath));
  return hash.digest('hex');
}

function parseChecksumFile(checksumPath) {
  if (!fs.existsSync(checksumPath)) {
    throw new Error(`SHA256SUMS not found at ${checksumPath}`);
  }
  const raw = fs.readFileSync(checksumPath, 'utf8');
  const map = new Map();
  for (const line of raw.split(/\r?\n/)) {
    const trimmed = line.trim();
    if (!trimmed) continue;
    const match = /^([0-9a-fA-F]{64})\s+\*?(.+)$/.exec(trimmed);
    if (!match) {
      throw new Error(`Malformed SHA256SUMS line: ${trimmed}`);
    }
    const digest = match[1].toLowerCase();
    const filename = path.basename(match[2].trim());
    if (map.has(filename)) {
      throw new Error(`Duplicate SHA256SUMS entry for ${filename}`);
    }
    map.set(filename, digest);
  }
  if (map.size === 0) {
    throw new Error(`SHA256SUMS at ${checksumPath} is empty`);
  }
  return map;
}

function selectTargets(rawTargets) {
  if (!rawTargets) return [...ALL_TARGETS];
  const byId = new Map(ALL_TARGETS.map((t) => [t.id, t]));
  const seen = new Set();
  const selected = [];
  for (const raw of rawTargets.split(',')) {
    const id = raw.trim();
    if (!id) continue;
    const target = byId.get(id);
    if (!target) {
      throw new Error(
        `Unknown target "${id}". Supported targets: ${ALL_TARGETS.map((t) => t.id).join(', ')}`
      );
    }
    if (!seen.has(id)) {
      seen.add(id);
      selected.push(target);
    }
  }
  if (selected.length === 0) {
    throw new Error('At least one target must be selected.');
  }
  return selected;
}

function copyExecutable(src, dst) {
  fs.mkdirSync(path.dirname(dst), { recursive: true });
  fs.copyFileSync(src, dst);
  fs.chmodSync(dst, 0o755);
}

function stagePackages(opts) {
  if (!SEMVER_RE.test(opts.version)) {
    throw new Error(
      `Invalid npm semver version "${opts.version}". Expected format like 0.1.0 or 0.1.0-rc.1 (without leading "v").`
    );
  }
  if (!opts.dist) {
    throw new Error('--dist is required');
  }
  if (!opts.out) {
    throw new Error('--out is required');
  }
  if (!fs.existsSync(LICENSE_PATH)) {
    throw new Error(`Repository LICENSE not found at ${LICENSE_PATH}`);
  }

  const distDir = path.resolve(opts.dist);
  const outDir = path.resolve(opts.out);
  const packagesDir = path.join(outDir, 'packages');
  const selectedTargets = selectTargets(opts.targets);

  let expectedChecksums = null;
  if (opts.verifyChecksums) {
    expectedChecksums = parseChecksumFile(path.join(distDir, 'SHA256SUMS'));
  }

  fs.rmSync(outDir, { recursive: true, force: true });
  fs.mkdirSync(packagesDir, { recursive: true });

  const mainTemplatePkg = JSON.parse(
    fs.readFileSync(path.join(MAIN_TEMPLATE_DIR, 'package.json'), 'utf8')
  );

  const stagedPlatformPackages = [];

  for (const target of selectedTargets) {
    const pkgDir = path.join(packagesDir, target.dirName);
    const binDir = path.join(pkgDir, 'bin');
    fs.mkdirSync(binDir, { recursive: true });

    const binaries = {};
    for (const tool of ['devloop', 'devloopd']) {
      const distName = `${tool}-${target.goos}-${target.goarch}${target.ext}`;
      const srcPath = path.join(distDir, distName);
      if (!fs.existsSync(srcPath)) {
        throw new Error(`Missing release binary: ${srcPath}`);
      }
      const stat = fs.statSync(srcPath);
      if (!stat.isFile() || stat.size === 0) {
        throw new Error(`Release binary is empty or not a regular file: ${srcPath}`);
      }
      const digest = sha256File(srcPath);
      if (expectedChecksums) {
        const expected = expectedChecksums.get(distName);
        if (!expected) {
          throw new Error(`Binary ${distName} is missing from SHA256SUMS`);
        }
        if (digest !== expected) {
          throw new Error(
            `Checksum mismatch for ${distName}: expected ${expected}, got ${digest}`
          );
        }
      }
      const dstPath = path.join(binDir, `${tool}${target.ext}`);
      copyExecutable(srcPath, dstPath);
      binaries[tool] = {
        distName,
        packagePath: `bin/${tool}${target.ext}`,
        size: stat.size,
        sha256: digest,
      };
    }

    fs.copyFileSync(LICENSE_PATH, path.join(pkgDir, 'LICENSE'));

    // Note: Linux binaries are compiled with CGO_ENABLED=0 (static), so we
    // intentionally omit "libc" to support both glibc and musl hosts.
    const platformPkgJson = {
      name: target.pkg,
      version: opts.version,
      description: `Prebuilt devloop and devloopd binaries for ${target.npmOs}/${target.npmCpu}`,
      license: mainTemplatePkg.license,
      repository: {
        type: mainTemplatePkg.repository.type,
        url: mainTemplatePkg.repository.url,
      },
      homepage: mainTemplatePkg.homepage,
      bugs: mainTemplatePkg.bugs,
      os: [target.npmOs],
      cpu: [target.npmCpu],
      files: ['bin/', 'LICENSE'],
      preferUnplugged: true,
      publishConfig: {
        access: 'public',
      },
    };

    fs.writeFileSync(
      path.join(pkgDir, 'package.json'),
      `${JSON.stringify(platformPkgJson, null, 2)}\n`,
      'utf8'
    );

    stagedPlatformPackages.push({
      name: target.pkg,
      version: opts.version,
      target: target.id,
      dir: path.relative(outDir, pkgDir),
      binaries,
    });
  }

  // Stage main package last. Always pin all 6 optionalDependencies to exact version.
  const mainDir = path.join(packagesDir, 'devloop');
  fs.mkdirSync(path.join(mainDir, 'bin'), { recursive: true });
  fs.mkdirSync(path.join(mainDir, 'lib'), { recursive: true });

  copyExecutable(
    path.join(MAIN_TEMPLATE_DIR, 'bin', 'devloop.js'),
    path.join(mainDir, 'bin', 'devloop.js')
  );
  copyExecutable(
    path.join(MAIN_TEMPLATE_DIR, 'bin', 'devloopd.js'),
    path.join(mainDir, 'bin', 'devloopd.js')
  );
  fs.copyFileSync(
    path.join(MAIN_TEMPLATE_DIR, 'lib', 'launcher.js'),
    path.join(mainDir, 'lib', 'launcher.js')
  );
  fs.copyFileSync(
    path.join(MAIN_TEMPLATE_DIR, 'README.md'),
    path.join(mainDir, 'README.md')
  );
  fs.copyFileSync(LICENSE_PATH, path.join(mainDir, 'LICENSE'));

  const optionalDependencies = {};
  for (const target of ALL_TARGETS) {
    optionalDependencies[target.pkg] = opts.version;
  }

  const stampedMainPkg = {
    ...mainTemplatePkg,
    version: opts.version,
    optionalDependencies,
  };
  delete stampedMainPkg.scripts;

  fs.writeFileSync(
    path.join(mainDir, 'package.json'),
    `${JSON.stringify(stampedMainPkg, null, 2)}\n`,
    'utf8'
  );

  const manifest = {
    version: opts.version,
    commit: opts.commit || null,
    verified_checksums: opts.verifyChecksums,
    platform_packages: stagedPlatformPackages,
    main_package: {
      name: stampedMainPkg.name,
      version: opts.version,
      dir: path.relative(outDir, mainDir),
    },
  };

  fs.writeFileSync(
    path.join(outDir, 'manifest.json'),
    `${JSON.stringify(manifest, null, 2)}\n`,
    'utf8'
  );

  return manifest;
}

if (path.resolve(process.argv[1] || '') === __filename) {
  try {
    const opts = parseArgs(process.argv.slice(2));
    const manifest = stagePackages(opts);
    process.stdout.write(`${JSON.stringify(manifest, null, 2)}\n`);
  } catch (err) {
    process.stderr.write(`${err.message}\n`);
    process.exit(1);
  }
}
