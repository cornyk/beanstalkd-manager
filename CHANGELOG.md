# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/).

## [Unreleased]

## [0.1.1] - unreleased

### Added
- Disconnect button, next to the refresh button and on the connection in the list. It
  asks first when the console still holds jobs, as they go back to ready.
- Connections not used for 30 minutes are closed, SSH tunnel included; the next action
  connects again. A connection stays open while an operation runs, or while the console
  waits for a job or has reserved one.

### Changed
- Laravel jobs open in the Laravel format instead of JSON, and the job list starts with
  their class name. The Laravel format also shows the data of `Queue::push('Class@method')`
  jobs, recognizes those of Laravel 4, and says when a job is encrypted.
- The app no longer opens the connection by itself when there is only one.
- Saving, adding or deleting a connection, or reloading the config, keeps the other
  connections open, with the jobs their console holds. Editing a connection that is not open no longer opens it. A
  connection cannot be changed or deleted while an operation runs on it.

### Fixed
- The icon of the open connection did not show whether it is connected (green) or failed (red).
- Windows: the text in the opened language and auto refresh lists touched the left border.
- The first change after the computer slept or the server restarted failed with a
  connection error: a connection that was idle is now checked before it is used.
- Deleting the open connection left an empty page when others remained.
- Disconnecting, reloading the config and quitting no longer wait (up to a minute) for a
  jump host that does not answer.
- After the computer slept, an SSH tunnel that is dead is noticed within seconds instead
  of up to a minute.
- A click next to the progress dialog hid it while the operation went on, so it could not
  be cancelled any more.
- Opening the console did not always put the cursor in its input; typing a space then
  closed it again.
- A job panel could show the job of the previous server when both have that job ID.
- Comments were lost when a connection was added to a config file that held nothing else,
  or with a comment behind `connections:`.
- "Format" and "Minify" in the job editor rounded integers beyond 2^53 and turned 1.0 into
  1; they now change only the white space.
- A job body that looked like PHP serialize with an absurd length closed the app.
- When burying jobs failed halfway, delayed jobs among them became ready.
- The progress dialog of an operation that ended at once could stay open forever.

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
