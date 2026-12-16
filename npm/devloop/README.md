# @uniclipboard/devloop

Prebuilt `devloop` CLI and `devloopd` local daemon binaries for [DevLoop](https://github.com/UniClipboard/devloop), an event-driven orchestrator for development tasks on GitHub.

## Installation

Install both `devloop` and `devloopd` globally with npm, pnpm, yarn, or bun:

```sh
npm install -g @uniclipboard/devloop
```

Or run once without a global install:

```sh
npx @uniclipboard/devloop --help
```

No `postinstall` scripts are used. Your package manager downloads only the single platform package matching your OS and CPU architecture via `optionalDependencies`, keeping the matching `devloop` and `devloopd` native binaries together in one directory.

## Verify

```sh
devloop --help
devloop doctor
devloopd -h
```

## Supported Platforms

| OS | Architecture | Platform Package |
|---|---|---|
| macOS | Apple Silicon (`arm64`) | `@uniclipboard/devloop-darwin-arm64` |
| macOS | Intel (`x64`) | `@uniclipboard/devloop-darwin-x64` |
| Linux (static, glibc & musl) | `x64` | `@uniclipboard/devloop-linux-x64` |
| Linux (static, glibc & musl) | `arm64` | `@uniclipboard/devloop-linux-arm64` |
| Windows | `x64` | `@uniclipboard/devloop-win32-x64` |
| Windows | `arm64` | `@uniclipboard/devloop-win32-arm64` |

## Documentation

See the full guides in the [UniClipboard/devloop](https://github.com/UniClipboard/devloop) repository.
