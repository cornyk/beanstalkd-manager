# Beanstalkd Manager

[简体中文](README.zh-CN.md) · English

A desktop app for looking into and managing [beanstalkd](https://beanstalkd.github.io/)
job queues: see which jobs are in each tube, read their bodies in a readable form,
and do everything you would otherwise type into `telnet`, directly or through an
SSH jump host.

Connections live in a local config file, so there is no server, no account and no
login: start the app, pick a server, get to work.

![Jobs of a tube with a Laravel job opened](docs/screenshots/jobs-light-en.png)

<p align="center">
  <img src="docs/screenshots/jobs-dark-zh-CN.png" width="49%" alt="Dark theme, Simplified Chinese">
  <img src="docs/screenshots/console-en.png" width="49%" alt="The console">
</p>

## Features

- **Tubes at a glance**: ready, delayed, reserved and buried counts for every tube,
  paused tubes marked, refreshed automatically.
- **Job lists** per tube and state, newest first, with a body preview, priority, age,
  time left and how often a job was reserved. Find any job by ID.
- **Readable bodies**: JSON (nested JSON strings expanded), Laravel queue payloads,
  PHP `serialize`, MessagePack, XML, form data and Protobuf (without a schema), also
  inside Base64, gzip, zlib and bzip2, plus GB18030 text and a hex view. Python
  pickle, Java serialization, zstd and a few others are recognized and shown as hex.
  Each job opens in the format its body matches; the other ways to read it are one
  tab away.
- **Every change the protocol allows**: put, edit, duplicate, kick, bury, move to
  another tube, delete (one or many), pause and resume tubes, delete all jobs of a
  state, and export or import jobs as JSON Lines.
- **A console** for anything else: a separate connection on which you type protocol
  commands (`use`, `watch`, `reserve`, `release`, `touch`, …), with the jobs it holds
  listed next to it.
- **SSH jump hosts**: log in with the SSH agent, a key file or a password (one of
  them, as in DataGrip or DBeaver). The first connection shows the host key
  fingerprint for you to confirm.
- **Read-only connections** for production: every change is blocked, in the
  interface and in the backend.
- **Adjustable layout**: drag the edges of the connection list, the tube list and the
  job panel (double-click an edge to reset it), or hide the connection list.
- **Connections close when you are done**: with the disconnect button, or by themselves
  after 30 minutes without use (not while the console holds a job).
- **Light, dark or system theme**, and **English, Simplified Chinese and Traditional Chinese**.
- Native builds for **macOS (Intel and Apple silicon), Windows and Linux**, around 10–20 MB.

### Command reference

| Protocol command | Where it is in the app |
|------------------|------------------------|
| `stats`, `stats-tube`, `list-tubes` | the header, the tube list, *Server stats* |
| `peek`, `peek-ready`, `peek-delayed`, `peek-buried`, `stats-job` | job list, job panel, *Find by ID* |
| `use` + `put` | *Put job*, *Duplicate*, *Import* |
| `delete` | *Delete* (also for a selection), *Delete all …* in the tube menu |
| `kick`, `kick-job` | *Kick* on a tube or a job |
| `bury` | *Bury* on a job |
| `pause-tube` | *Pause* / *Resume* on a tube |
| `watch`, `ignore`, `reserve`, `release`, `touch`, anything else | the console |

### How jobs are listed

beanstalkd has no command that lists jobs, and none that reports the newest job
ID. The app therefore asks about job IDs in batches, from the newest downwards
(`stats-job` requests, pipelined, so thousands of IDs take a fraction of a second
even through a tunnel). It never writes anything to find them.

The newest ID is an estimate: the larger of `total-jobs` and the newest job the
`peek` commands can see, followed by a look at the next IDs until 4096 in a row do
not exist. Without a binlog, `total-jobs` is exactly the newest ID. With a binlog,
jobs created after a gap of more than 4096 deleted or reserved jobs are not
listed; *Find by ID* still finds them. The status bar shows the estimate.

### Changing jobs

beanstalkd cannot change a job. Editing and moving reserve the job by ID
(`reserve-job`, beanstalkd 1.12+), put the new version and delete the old one,
keeping the state: a buried job stays buried, a delayed job keeps the delay it has
left. While this happens no worker can take the job, and if putting fails the old
job is put back as it was. Jobs that a worker is processing (reserved) cannot be
changed. The protocol has no transactions: if the connection breaks between putting
the new job and deleting the old one, both exist, and the app says so.

## Installation

Download the package for your system from the [Releases](../../releases) page.

| System | Package | Notes |
|--------|---------|-------|
| macOS (Apple silicon) | `bsm-<version>-darwin-arm64.zip` | Unzip and move the app to Applications. The app is not notarized: the first time, right-click it and choose **Open**, or run `xattr -dr com.apple.quarantine "/Applications/Beanstalkd Manager.app"`. |
| macOS (Intel) | `bsm-<version>-darwin-amd64.zip` | Same as above. |
| Windows 10/11 (x64) | `bsm-<version>-windows-amd64.exe` | Uses the WebView2 runtime that ships with Windows 10/11. The binary is unsigned, so SmartScreen may ask once: **More info → Run anyway**. |
| Windows 11 (ARM) | `bsm-<version>-windows-arm64.exe` | Same as above. |
| Debian 12+ / Ubuntu 22.04+ | `beanstalkd-manager_<version>_amd64.deb`<br>`beanstalkd-manager_<version>_arm64.deb` | `sudo apt install ./beanstalkd-manager_<version>_<arch>.deb` installs the dependencies and adds a menu entry. Remove with `sudo apt remove beanstalkd-manager`. |
| Other Linux | `bsm-<version>-linux-amd64`<br>`bsm-<version>-linux-arm64` | A single binary. Needs GTK 3, WebKit2GTK 4.1 and glibc 2.34+. Run `chmod +x` once. |

## Configuration

**In the app:** click **+** next to *Connections* to add one, or hover a connection
and click the pencil to edit, duplicate or delete it. **Test** connects with the
entered settings before you save. When editing, leave a password empty to keep the
stored one: stored passwords are never shown in the app.

![Connection editor](docs/screenshots/conn-editor-en.png)

**In the config file:** connections live in a YAML file that you can also edit by hand
(**Open config file** opens it in your text editor; click **Reload** afterwards). The
app only rewrites the entry you change and keeps your comments. On first start it
writes a commented template here:

| System  | Location |
|---------|----------|
| macOS   | `~/Library/Application Support/beanstalkd-manager/config.yaml` |
| Windows | `%AppData%\beanstalkd-manager\config.yaml` |
| Linux   | `~/.config/beanstalkd-manager/config.yaml` (or `$XDG_CONFIG_HOME/...`) |

Set `BSM_CONFIG=/path/to/config.yaml` to use a different file.

```yaml
connections:
  - name: Local
    host: 127.0.0.1

  - name: Production
    host: 10.0.1.20            # as seen from the jump host
    read_only: true
    ssh:
      host: jump.example.com
      user: deploy
      key_file: ~/.ssh/id_ed25519
```

| Field | Required | Description |
|-------|----------|-------------|
| `name` | yes | Display name, unique |
| `host` | yes | beanstalkd host name or IP; with `ssh`, as seen from the jump host |
| `port` | no | Default 11300 |
| `read_only` | no | `true` blocks every change |
| `ssh.host` | with `ssh` | Jump host |
| `ssh.port` | no | Default 22 |
| `ssh.user` | with `ssh` | Login user |
| `ssh.key_file` | for key file login | Private key file |
| `ssh.passphrase` | no | Passphrase of `key_file`, if it is encrypted |
| `ssh.password` | for password login | Password (also answers keyboard-interactive prompts) |

The login method follows from the fields you set, and only that method is used:

| Method | Fields | Uses |
|--------|--------|------|
| SSH agent (default) | neither `key_file` nor `password` | the keys of the SSH agent, then `~/.ssh/id_ed25519`, `id_ecdsa`, `id_rsa` (those without a passphrase). Pick this if `ssh` to the jump host works in your terminal |
| Key file | `key_file` (and `passphrase`) | only that key |
| Password | `password` | only the password |

Setting both `key_file` and `password` is an error.

Unknown keys are rejected, so a typo such as `hots` is reported instead of being
silently ignored. UI preferences (theme, language) are stored next to the config in
`settings.json`.

### SSH host keys

Jump host keys are checked against `~/.ssh/known_hosts` and the app's own
`known_hosts` next to the config file. A key that is in neither is shown with its
fingerprint for you to compare (ask whoever runs the host:
`ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub`); confirmed keys go into the app's
file. A key that differs from the recorded one is refused; remove the old line from
`known_hosts` once you know why it changed.

![Fingerprint prompt](docs/screenshots/hostkey-en.png)

> **Security:** passwords and passphrases are stored in plain text in the config
> file, readable only by your user (mode 0600). Prefer keys and the SSH agent, use
> `read_only` for servers you only need to look at, and never commit the file.
> beanstalkd itself has no authentication or encryption: anyone who can reach its
> port can do everything this app can.

## Keyboard shortcuts

| Action | Shortcut |
|--------|----------|
| Open a job | Click |
| Select several / a range | Ctrl/⌘-click, Shift-click, checkboxes |
| Select all listed jobs | Ctrl/⌘ + A |
| Delete the selection | Delete, ⌘ + Backspace |
| Find a job by ID | Ctrl/⌘ + G |
| Show / hide the console | Ctrl/⌘ + \` |
| Hide / show the connection list | Ctrl/⌘ + B |
| Earlier console commands | ↑ / ↓ in the console |
| Refresh | F5, Ctrl/⌘ + R |
| Confirm / close a dialog, close the job panel | Enter / Esc |

## Building from source

Requirements: Go 1.27+ and the [Wails](https://wails.io) CLI v2.17.2. There is no
frontend build step: the UI is plain HTML, CSS and JavaScript with a vendored copy
of Alpine.js, so Node.js is not needed.

```sh
go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.2
wails dev                                   # run with live reload
scripts/build.sh                            # release packages into dist/
```

- **macOS** builds both architectures with `scripts/build.sh darwin` (Xcode command line tools required).
- **Windows** builds can be cross-compiled from macOS or Linux (`scripts/build.sh windows`).
- **Linux** builds need `libgtk-3-dev` and `libwebkit2gtk-4.1-dev`, plus `-tags webkit2_41`.

No Go on your machine? Every script falls back to a Docker image with the full
toolchain: `scripts/dev.sh <command>` runs any command inside it, and
`scripts/build.sh` on Linux produces the Linux and Windows packages that way.
macOS packages can only be built on a Mac; the GitHub Actions workflow
([`.github/workflows/build.yml`](.github/workflows/build.yml)) builds every package
(macOS, Windows and Linux, each for x86-64 and ARM64) on every push and attaches
them to a release for every `v*` tag.

## Development

```sh
scripts/test.sh                 # all tests: unit, integration, UI (beanstalkd and an SSH server in Docker)
scripts/dev.sh go test ./...    # unit tests only
scripts/build.sh linux && scripts/gui-smoke.sh /tmp/shots   # screenshot the real app on Xvfb
```

```
main.go, app.go, queue.go, ops.go, console.go, errors.go, settings.go   Wails bindings
internal/beanstalk   protocol client: commands, pipelining, scans, replace/move
internal/tunnel      SSH jump host: auth, known_hosts, reconnects
internal/payload     body formats: detection and rendering
internal/config      config file: locate, parse, validate, edit in place
internal/i18n        backend messages in zh-CN / zh-TW / en
frontend/            index.html, app.js (Alpine.js), format.js, i18n.js, icons.js, style.css
tools/seed           fills a test server with sample jobs
scripts/             build, test and screenshot helpers
```

See [CONTRIBUTING.md](CONTRIBUTING.md) before opening a pull request.

## Known limitations

- Listing is a scan from an estimated newest ID (see *How jobs are listed*).
- Editing, moving and burying a single job need beanstalkd 1.12 or newer
  (`reserve-job`); older servers answer `UNKNOWN_COMMAND`.
- One jump host per connection; `ProxyJump` chains and `~/.ssh/config` are not read.
  The SSH agent is not used on Windows.
- Large jobs: a list page reads at most about 4 MB of bodies for its previews (the
  protocol only sends whole bodies), the job panel shows at most 256 KB per view
  (highlighted up to 128 KB), and jobs over 1 MB cannot be edited in the app. Save
  the body to a file to see all of it.

## License

[MIT](LICENSE). Third-party components and their licenses are listed in
[THIRD_PARTY_NOTICES.txt](THIRD_PARTY_NOTICES.txt).
