# HomeRoll

**HomeRoll** is a local-first, BYOS (Bring Your Own Storage) family photo aggregation, deduplication, and multi-device sync hub.

## Vision

Family photos are fragmented across devices and clouds — Apple Photos on Mac/iPhone, Aliyun OSS / S3 buckets, Google Photos subscriptions, YiKe (一刻相册) exports, and old external hard drives. **HomeRoll** unifies them without forcing family members to abandon their existing habits:

- **4-layer family asset ledger (SQLite)**: `Family → Member → Source → Asset → Replica`
- **Read-only source scanning**: never mutates original libraries or drives during indexing
- **Two-stage deduplication**: exact SHA-256 + perceptual visual clustering, auto-picking the highest-quality canonical master (preserving EXIF, RAW+JPG / Live Photo pairs, and reliable capture dates)
- **Plan → Review → Apply**: dry-run sync & archive plans with human visual confirmation before writing to target storage
- **Local-first & BYOS**: cross-platform Go Core (`homeroll-core`) + Tauri 2 desktop shell (`macOS`, `Windows`, `Linux`) + lightweight macOS Swift PhotoKit helper

## Architecture (DeskLoop Track 3: Thin Shell + Thick Core)

```text
homeroll/
├── core/                   # Portable Go Core (CLI + HTTP/RPC daemon + SQLite ledger + connectors)
├── desktop/                # Tauri 2 + React + TypeScript cross-platform desktop UI
├── helpers/
│   └── apple-photos/       # macOS-only Swift PhotoKit read-only bridge
├── docs/                   # Architecture & connector specs
├── .agents/skills/         # Project-local verification skill (DeskLoop)
├── AGENTS.md               # Single source of truth for AI agent conventions
└── Makefile                # Build, test, and dev shortcuts
```

## Quickstart

```bash
# Run Go Core unit tests
make test-core

# Build Go Core CLI
make build-core

# Scan a local folder into a local SQLite ledger (read-only)
./core/bin/homeroll-core scan --db /tmp/homeroll.db --source-name "Sample" --path /path/to/photos

# Show summary & exact duplicates
./core/bin/homeroll-core summary --db /tmp/homeroll.db
./core/bin/homeroll-core dedupe --db /tmp/homeroll.db

# Run desktop frontend checks
make test-desktop
```
