<div align="center">

<img src="./public/brand.png" alt="yShell Logo" width="96" height="96" />

# yShell

**A lightweight, secure, AI-assisted desktop SSH / SFTP & visual workflow workbench**

[![Go Version](https://img.shields.io/badge/Go-1.26+-00ADD8?style=flat-square&logo=go&logoColor=white)](https://go.dev/)
[![Wails v2](https://img.shields.io/badge/Wails-v2-df0000?style=flat-square)](https://wails.io/)
[![Vue 3](https://img.shields.io/badge/Vue-3.5-4FC08D?style=flat-square&logo=vuedotjs&logoColor=white)](https://vuejs.org/)
[![License](https://img.shields.io/badge/License-MIT-34c769?style=flat-square)](./LICENSE)
[![Platform](https://img.shields.io/badge/Platform-macOS%20%7C%20Windows-222222?style=flat-square)]()

[简体中文](./README.md) | [English](./README.en.md)

</div>

---

## Overview

**yShell** is a native desktop SSH workbench built with **Go + Wails v2 + Vue 3**. Originally started on Electron and migrated to a Go + Wails native core, it packs multi-tab SSH terminals, SFTP file management with automatic edit backups, an OpenAI-compatible AI operations copilot, and a Vue Flow DAG workflow engine into a single **~5.1 MB** macOS `.dmg` bundle.

- **Lightweight Native Core**: Fast startup, minimal memory footprint, native Go SSH/SFTP engine without bundling Chromium.
- **Unified Three-Pane Workspace**: Resizable & collapsible SFTP browser, `xterm.js` terminal, and AI copilot/transfer/workflow dock.
- **Local-First Security**: Credentials are encrypted locally with **AES-256-GCM** backed by macOS Keychain, paired with host-key verification and destructive-command guardrails.

---

## Screenshots & Features

> All screenshots below were rendered using fictitious demo hosts and RFC 5737 documentation IPs (`192.0.2.x`, `198.51.100.x`, `203.0.113.x`).

### 1. SSH Host Manager & Multi-Session Tabs

- Password and private-key authentication, group tree filtering, instant search across host name / IP / group, and one-click JSON export.
- Real-time connection loading indicators across toolbar, status column, and sidebar tree.
- Prioritizes **`ssh-ed25519`** during host-key negotiation and blocks unexpected host fingerprint changes.

![Host Management](./docs/screenshots/01-hosts.png)

---

### 2. Three-Pane Workbench (SFTP + Terminal + AI Copilot)

- **SFTP Explorer**: Resizable left dock (`190px–600px` persisted width) with horizontal scrolling for deep directory trees and long filenames, drag-and-drop uploads with overwrite prompts, download queue, and safe remote ZIP/TAR extraction.
- **Interactive Terminal**: Powered by `@xterm/xterm` with fit/search addons and direct text-selection analysis via the AI panel.
- **AI Operations Copilot**: Supports conversational command generation and multi-step deployment planning under configurable permission modes (`Request Approval` vs. `Full Access`) with automatic post-command diagnostics.

![Three-Pane Workbench](./docs/screenshots/02-workbench.png)

---

### 3. Built-in Remote Text Editor & Auto-Backup Rollback

Click any remote config file or script in the SFTP tree to edit it directly above the live terminal:

- **Multi-Tab Editing & Vertical Split**: Open multiple remote files side-by-side in tabs with unsaved dirty indicators, line numbers, `Cmd/Ctrl + S` quick save, and a draggable splitter between the editor and terminal (double-click to toggle full-screen terminal).
- **Encoding & Format Preservation**: Guards against binary files and mixed line endings (up to 1 MB UTF-8 files) while preserving original BOM, LF/CRLF newlines, and remote file permissions/ownership.
- **Conflict Detection & Automatic Backups**: Verifies the remote SHA-256 content version before atomic save to prevent blind overwrites, automatically creating timestamped backups (`*.workbench-backup-*`) that can be browsed and restored in one click via **Backups & Restore**.

![Remote Text Editor & Split Terminal](./docs/screenshots/06-editor.png)

---

### 4. Visual Workflow Builder (DAG Engine)

Built with **Vue Flow** on the frontend and a concurrent Go DAG runner on the backend, supporting both manual graph authoring and **one-prompt AI workflow generation**:

- **Flow Control**: `start`, `end`, `if_else` (multi-condition/regex branching), `classifier` (LLM intent routing)
- **SSH / SFTP**: `upload`, `move`, `extract`, `tail`, `command` (bound strictly to the target server session, with `continueOnError` support)
- **AI & Operations**: `llm`, `template`, `approval` (human-in-the-loop pause), `delay`, `http` (webhook/REST notifications)

![Visual Workflow Editor](./docs/screenshots/03-workflow.png)

---

### 5. Execution History & Trace Replay

- Categorizes and filters past runs (`Workflow`, `AI Action`, `Quick Task`) across time buckets and statuses.
- Inspects per-node duration bars, stdout/stderr outputs, errors, and jumps straight back to the DAG canvas.

![Execution History](./docs/screenshots/04-history.png)

---

### 6. OpenAI-Compatible Multi-Model Profiles

- Includes quick presets for **DeepSeek**, **OpenAI**, and **Google Gemini**, while working with any OpenAI-compatible endpoint or local model runtime (e.g., Ollama / vLLM) with multi-profile switching.

![Model Settings](./docs/screenshots/05-model-settings.png)

---

## Security Architecture

- **AES-256-GCM Credential Storage** ([backend/crypto.go](./backend/crypto.go)): Passwords, key passphrases, and model API keys are sealed (`v1:` prefix) using a 32-byte master key stored in the macOS Keychain (`com.yoyong.ssh.masterkey`) or a `0600` keyfile fallback.
- **Destructive Command Guardrails** ([backend/assistant.go](./backend/assistant.go)): Requires explicit user confirmation for high-risk commands (`rm`, `rmdir`, `shred`, `find -delete`, `docker ... prune/rm/rmi`, `git clean`) and rejects relative delete globs (`rm -rf ./*`).
- **Safe Remote Archive Extraction** ([backend/types.go](./backend/types.go)): Validates archive entries against `..` path traversal and symlinks before extraction.

---

## Project Structure

```text
.
├── main.go                       # Wails v2 entrypoint & macOS window setup
├── wails.json                    # Wails project configuration
├── backend/                      # Go backend (SSH, SFTP, DAG workflow engine, crypto, store)
├── src/                          # Vue 3 frontend (workbench, xterm, Vue Flow editor, bridge)
├── scripts/package-wails-macos.cjs # macOS arm64 build, ad-hoc signing & DMG packager
├── build/                        # macOS app icon & Info.plist
└── tests/                        # Frontend & workflow engine test suite
```

---

## Development & Packaging

### Prerequisites

- **Go** `1.26+`
- **Node.js** `20+`
- **Wails CLI v2**:
  ```bash
  go install github.com/wailsapp/wails/v2/cmd/wails@latest
  wails doctor
  ```

### Run in Development

```bash
npm install
npm run wails:dev
```

### Run Tests

```bash
go test -v ./backend/...

node --test \
  tests/server-config.test.cjs \
  tests/sftp-refresh.test.cjs \
  tests/history-view.test.cjs \
  tests/panel-layout.test.cjs \
  tests/chat-scroll.test.cjs \
  tests/remote-delete.test.cjs \
  tests/workflow-engine.test.cjs
```

### Package macOS `.dmg`

```bash
npm run package:wails:mac
```

Artifacts are generated inside `release/`.

---

## License

Released under the [MIT License](./LICENSE).
