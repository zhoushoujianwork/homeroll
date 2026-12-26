---
name: homeroll-verify
description: Project-local verification checklist and commands for HomeRoll (Go Core, React/Tauri 2 desktop shell, macOS Apple Photos helper, and DeskLoop Track 3 closed-loop checks).
metadata:
  version: "0.1.0"
---

# homeroll-verify

Run these verification stages in order before merging any task branch into `dev`:

## 1. Go Core Headless Tests & Cross-Platform Check

```bash
cd core
go test -v -race ./...
GOOS=windows GOARCH=amd64 go build ./cmd/homeroll-core
rm -f homeroll-core.exe
```

## 2. Desktop Frontend Typecheck & Production Build

```bash
cd desktop
pnpm typecheck
pnpm build
```

## 3. Tauri Rust Shell Check (when `desktop/src-tauri` changes)

```bash
cd desktop/src-tauri
cargo check
```

## 4. macOS Apple Photos Helper Typecheck (when `helpers/apple-photos` changes)

```bash
swiftc -typecheck helpers/apple-photos/Sources/main.swift
```

## 5. End-to-End Core Smoke Test

Run `make smoke-core` to execute a real temporary multi-source scan (exact duplicate + date recovery + dry-run plan) and verify JSON output against expected counts.
