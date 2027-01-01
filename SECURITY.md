# Security Policy

RollMori handles personal family photos, local catalogs, LAN pairing keys, and user-supplied object storage credentials (BYOS). We take security and privacy reports seriously.

## Supported Versions

Security fixes land on `dev` first and are included in the next signed release from `main`.

| Branch / Channel | Supported |
| --- | --- |
| Latest release tag on `main` | Yes |
| `dev` integration branch | Yes |
| Older tags | Best-effort; please upgrade to the latest release |

## Reporting a Vulnerability

**Please do not open a public GitHub issue or discussion for an undisclosed security vulnerability.**

1. Use **GitHub Private Vulnerability Reporting** on this repository (`Security → Advisories → Report a vulnerability`), or contact the maintainer privately if advisories are unavailable.
2. Include:
   - Affected component (`core`, `desktop`, `helpers`, `plugins/homeroll`, `core/pkg/source/*`, or `core/pkg/photoprint/*`)
   - Commit SHA or app version/build from `version.json`
   - Minimal reproduction steps using **synthetic media, fake credentials, and loopback endpoints only**
   - Potential impact and any suggested remediation

Never attach real family photos, SQLite ledgers, OAuth client secrets, pairing QR codes, `homeroll-pair://` links, signed S3 URLs, or cloud access keys.

## Key Security Boundaries in RollMori

- **Read-only scanning**: `source.Scanner` implementations must never modify or delete source files or access private Apple Photos databases directly.
- **Explicit approval for side effects**: Downloads, archive writes, credential sharing, photo printing, and reversible Trash cleanup require preview and confirmation.
- **Localhost & LAN separation**: Desktop management APIs bind to loopback (`127.0.0.1`), separate from the LAN mobile receiver (`homeroll-pair://v1/lan`, X25519 + AES-256-GCM). Never expose local HTTP endpoints to the public internet.
- **Shared cloud credentials (BYOS)**: Household AK/SK sharing is designed for trusted family members only. Revoking a phone pairing does **not** invalidate an already shared cloud key — if a key leaks or a device leaves your household, disable and rotate the key directly at your cloud provider. See [docs/FAMILY_CLOUD.md](docs/FAMILY_CLOUD.md) and [docs/OBJECT_STORAGE.md](docs/OBJECT_STORAGE.md).
- **Compile-time plugins**: Source connectors (`core/pkg/source`) and photo printer drivers (`core/pkg/photoprint`) are compiled into Core after PR review. RollMori does not download or execute arbitrary third-party runtime binaries.
