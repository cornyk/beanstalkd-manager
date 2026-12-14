# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/).

## [Unreleased]

## [0.1.0] - 2026-12-14

### Added
- First version.
- Connections to beanstalkd, directly or through an SSH jump host (SSH agent, key
  file or password; host key fingerprint confirmation; reconnects), stored in a
  local YAML file that can be edited in the app (add, edit, test, duplicate, delete)
  or by hand. Read-only connections.
- Server and tube statistics with automatic refresh; job lists per tube and state
  (newest first, found by scanning job IDs without writing to the server); find by ID.
- Job bodies decoded from JSON, Laravel queue payloads, PHP serialize, MessagePack,
  XML, form data, Protobuf, Base64, gzip, zlib, bzip2 and GB18030, with a hex view.
- Put, edit, duplicate, kick, bury, move, delete and bulk actions; pause and resume
  tubes; delete all jobs of a state; export and import as JSON Lines. Edits and moves
  keep the job's state.
- A console for protocol commands on a dedicated connection.
- Resizable connection list, tube list and job panel; the connection list can be hidden.
- Light, dark and system themes; English, Simplified Chinese and Traditional Chinese.
- Packages for macOS (amd64, arm64), Windows (amd64, arm64) and Linux (amd64, arm64;
  plain binary and .deb).
