# Security policy

## Reporting a vulnerability

Please **do not** open a public issue for security problems. Use GitHub's
[private vulnerability reporting](../../security/advisories/new) instead, and include
the steps to reproduce and the affected version. You should get a reply within a week.

## How the app handles credentials and servers

- SSH passwords and key passphrases are kept in the local config file only and are
  sent nowhere except to the jump host of that connection.
- Stored passwords never travel back to the UI layer: the connection editor shows
  empty password fields ("leave empty to keep"), and duplicating or testing a
  connection reuses the stored values inside the backend.
- The config file is created and rewritten with mode `0600`, through a temporary file
  that replaces it atomically. The app does not encrypt the file; protect it like any
  other secret, and prefer private keys and the SSH agent over passwords.
- Jump host keys are verified against `~/.ssh/known_hosts` and the app's own
  `known_hosts`. An unknown key is only trusted after the user confirms its
  fingerprint; a changed key is always refused.
- beanstalkd has no authentication and no encryption. Without a jump host, the
  protocol travels in plain text over the network; use SSH for anything but a
  trusted network.
- Listing and refreshing never change a server. Read-only connections refuse every
  change in the backend, and their console only runs viewing commands.
- Job bodies are only displayed, never executed: decoders build text, and the UI
  escapes it before showing it. Decompression is capped at 32 MB.
