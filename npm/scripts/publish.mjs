#!/usr/bin/env node
import fs from 'node:fs';
import path from 'node:path';
import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

const __filename = fileURLToPath(import.meta.url);

function usage() {
  return [
    'Usage: node npm/scripts/publish.mjs --stage <dir> [options]',
    '',
    'Publishes platform packages first and @uniclipboard/devloop last.',
    '',
    'Options:',
    '  --stage <dir>      Staging directory produced by stage.mjs',
    '  --tag <dist-tag>   npm dist-tag (default: "next" for prereleases, else "latest")',
    '  --dry-run          Pass --dry-run to npm publish (never contacts registry for write)',
    '  --provenance       Pass --provenance to npm publish (GitHub Actions OIDC)',
    '  --registry <url>   Optional custom npm registry URL',
    '  --receipt <path>   Optional path to write JSON publish receipt',
  ].join('\n');
}

function parseArgs(argv) {
  const opts = {
    stage: '',
    tag: '',
    dryRun: false,
    provenance: false,
    registry: '',
    receipt: '',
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
      case '--stage':
        opts.stage = next();
        break;
      case '--tag':
        opts.tag = next();
        break;
      case '--dry-run':
        opts.dryRun = true;
        break;
      case '--provenance':
        opts.provenance = true;
        break;
      case '--registry':
        opts.registry = next();
        break;
      case '--receipt':
        opts.receipt = next();
        break;
      default:
        throw new Error(`Unknown option: ${arg}`);
    }
  }
  return opts;
}

function npmCommand() {
  return process.platform === 'win32' ? 'npm.cmd' : 'npm';
}

function versionAlreadyPublished(pkgName, version, registry) {
  const args = ['view', `${pkgName}@${version}`, 'version', '--json'];
  if (registry) {
    args.push('--registry', registry);
  }
  const res = spawnSync(npmCommand(), args, {
    encoding: 'utf8',
    stdio: ['ignore', 'pipe', 'pipe'],
  });
  if (res.status !== 0) {
    return false;
  }
  try {
    return JSON.parse(res.stdout.trim()) === version;
  } catch {
    return res.stdout.trim() === version;
  }
}

function publishOne(pkgInfo, stageDir, opts, distTag) {
  const pkgDir = path.join(stageDir, pkgInfo.dir);
  const pkgJsonPath = path.join(pkgDir, 'package.json');
  if (!fs.existsSync(pkgJsonPath)) {
    throw new Error(`Staged package.json missing at ${pkgJsonPath}`);
  }
  const pkgJson = JSON.parse(fs.readFileSync(pkgJsonPath, 'utf8'));
  if (pkgJson.name !== pkgInfo.name || pkgJson.version !== pkgInfo.version) {
    throw new Error(
      `Manifest mismatch for ${pkgDir}: expected ${pkgInfo.name}@${pkgInfo.version}, found ${pkgJson.name}@${pkgJson.version}`
    );
  }
  if (pkgJson.scripts && Object.keys(pkgJson.scripts).length > 0) {
    throw new Error(`Refusing to publish ${pkgInfo.name}: unexpected lifecycle scripts present`);
  }
  const binDir = path.join(pkgDir, 'bin');
  if (fs.existsSync(binDir)) {
    for (const entry of fs.readdirSync(binDir)) {
      if (entry.endsWith('.exe')) continue;
      const fullPath = path.join(binDir, entry);
      const mode = fs.statSync(fullPath).mode;
      if ((mode & 0o111) === 0) {
        throw new Error(
          `Refusing to publish ${pkgInfo.name}: ${fullPath} is not executable (mode 0${(mode & 0o777).toString(8)})`
        );
      }
    }
  }

  if (!opts.dryRun && versionAlreadyPublished(pkgInfo.name, pkgInfo.version, opts.registry)) {
    return {
      name: pkgInfo.name,
      version: pkgInfo.version,
      status: 'skipped_existing',
      tag: distTag,
    };
  }

  const args = ['publish', '--access', 'public', '--tag', distTag];
  if (opts.provenance) {
    args.push('--provenance');
  }
  if (opts.dryRun) {
    args.push('--dry-run');
  }
  if (opts.registry) {
    args.push('--registry', opts.registry);
  }

  const res = spawnSync(npmCommand(), args, {
    cwd: pkgDir,
    encoding: 'utf8',
    stdio: ['ignore', 'pipe', 'pipe'],
  });

  if (res.status !== 0) {
    throw new Error(
      `npm ${args.join(' ')} failed for ${pkgInfo.name}@${pkgInfo.version} (exit ${res.status}):\n${res.stderr || res.stdout}`
    );
  }

  return {
    name: pkgInfo.name,
    version: pkgInfo.version,
    status: opts.dryRun ? 'dry_run_ok' : 'published',
    tag: distTag,
  };
}

function main() {
  const opts = parseArgs(process.argv.slice(2));
  if (!opts.stage) {
    throw new Error('--stage is required');
  }
  const stageDir = path.resolve(opts.stage);
  const manifestPath = path.join(stageDir, 'manifest.json');
  if (!fs.existsSync(manifestPath)) {
    throw new Error(`manifest.json not found at ${manifestPath}`);
  }
  const manifest = JSON.parse(fs.readFileSync(manifestPath, 'utf8'));
  const distTag = opts.tag || (manifest.version.includes('-') ? 'next' : 'latest');

  if (!Array.isArray(manifest.platform_packages) || manifest.platform_packages.length !== 6) {
    throw new Error(
      `Refusing to publish: expected 6 staged platform packages in manifest.json, found ${
        Array.isArray(manifest.platform_packages) ? manifest.platform_packages.length : 0
      }.`
    );
  }

  const ordered = [...manifest.platform_packages, manifest.main_package];
  const results = [];
  for (const pkgInfo of ordered) {
    results.push(publishOne(pkgInfo, stageDir, opts, distTag));
  }

  const receipt = {
    version: manifest.version,
    commit: manifest.commit || null,
    tag: distTag,
    dry_run: opts.dryRun,
    provenance: opts.provenance,
    packages: results,
  };

  if (opts.receipt) {
    fs.mkdirSync(path.dirname(path.resolve(opts.receipt)), { recursive: true });
    fs.writeFileSync(opts.receipt, `${JSON.stringify(receipt, null, 2)}\n`, 'utf8');
  }
  process.stdout.write(`${JSON.stringify(receipt, null, 2)}\n`);
}

if (path.resolve(process.argv[1] || '') === __filename) {
  try {
    main();
  } catch (err) {
    process.stderr.write(`${err.message}\n`);
    process.exit(1);
  }
}
