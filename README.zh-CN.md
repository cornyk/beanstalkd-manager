# Beanstalkd 管理器

简体中文 · [English](README.md)

查看和管理 [beanstalkd](https://beanstalkd.github.io/) 任务队列的桌面工具：看每个 tube
里有哪些任务，把任务内容解析成可读的格式；以前要在 `telnet` 里敲的命令，都可以在界面里完成。
可以直连，也可以经 SSH 跳板机连接。

连接信息保存在本机的配置文件里，没有服务端，也不用注册登录：打开程序，选一个服务器就能用。

![打开了一个 Laravel 任务的任务列表](docs/screenshots/jobs-light-en.png)

<p align="center">
  <img src="docs/screenshots/jobs-dark-zh-CN.png" width="49%" alt="深色主题，简体中文">
  <img src="docs/screenshots/console-en.png" width="49%" alt="控制台">
</p>

## 功能

- **tube 一览**：每个 tube 的 ready、delayed、reserved、buried 数量，暂停的 tube 有标记，自动刷新。
- **任务列表**：按 tube 和状态列出任务，从新到旧，显示内容预览、优先级、已存在时间、剩余时间和被取出的次数；可以按 ID 查找任意任务。
- **内容解析**：JSON（字符串里嵌套的 JSON 会展开）、Laravel 队列任务、PHP `serialize`、MessagePack、XML、表单数据、Protobuf（无需 .proto），也能解开外层的 Base64、gzip、zlib、bzip2，另外支持 GB18030 文本和十六进制视图。Python pickle、Java 序列化、zstd 等格式能识别，以十六进制显示。打开任务时按内容自动识别，直接显示匹配上的格式，其他格式可以点标签切换。
- **协议允许的修改都能做**：投递、编辑、复制、Kick、Bury、移动到其他 tube、删除（可多选）、暂停和恢复 tube、按状态清空，以及按 JSON Lines 导出导入。
- **控制台**：一条独立连接，直接输入协议命令（`use`、`watch`、`reserve`、`release`、`touch` 等），旁边列出它取出的任务。
- **SSH 跳板机**：登录方式三选一（SSH agent、私钥文件、密码，和 DataGrip、DBeaver 的做法一样）。第一次连接时显示主机指纹，确认后才连接。
- **可调整的布局**：连接栏、tube 列表、任务详情的边缘都可以拖动调整宽度（双击边缘恢复默认），连接栏也可以整个收起。
- **断开连接**：可以手动断开；空闲 30 分钟后也会自动断开（控制台还占着任务时不会断开），下次操作时自动重连。
- **只读连接**：适合生产环境，界面和后端都会拒绝一切修改。
- **浅色、深色、跟随系统**三种主题，**简体中文、繁体中文、英文**三种语言。
- **macOS（Intel 和 Apple 芯片）、Windows、Linux** 原生程序，10–20 MB 左右。

### 命令对照

| 协议命令 | 在界面里的位置 |
|----------|----------------|
| `stats`、`stats-tube`、`list-tubes` | 顶部统计、tube 列表、“服务器统计” |
| `peek`、`peek-ready`、`peek-delayed`、`peek-buried`、`stats-job` | 任务列表、任务详情、“按 ID 查找” |
| `use` + `put` | “投递任务”、“复制为新任务”、“导入” |
| `delete` | “删除”（可多选），tube 菜单里的“清空” |
| `kick`、`kick-job` | tube 或任务上的 “Kick” |
| `bury` | 任务上的 “Bury” |
| `pause-tube` | tube 上的“暂停”/“恢复” |
| `watch`、`ignore`、`reserve`、`release`、`touch` 及其他命令 | 控制台 |

### 任务是怎么列出来的

beanstalkd 协议没有列出任务的命令，也没有查询最新任务 ID 的命令。所以程序从最新的 ID
开始往前，按 ID 批量查询（`stats-job` 流水线发送，经过跳板机时几千个 ID 也只要零点几秒）。
查找过程不会往服务器写任何东西。

最新 ID 是估算的：取 `total-jobs` 和 `peek` 能看到的最新任务中较大的一个，再往后查，直到连续
4096 个 ID 都不存在。没有开 binlog 时，`total-jobs` 就是最新 ID。开了 binlog 并重启过时，如果新任务
排在一段超过 4096 个已删除或正被处理的任务之后，列表里会缺少它们，但“按 ID 查找”仍然能找到。
状态栏会显示估算值。

### 修改任务

beanstalkd 不能修改任务。编辑和移动时，程序先按 ID 占住任务（`reserve-job`，需要 beanstalkd
1.12+），投递新任务，再删除原任务，并保持原来的状态：buried 仍是 buried，delayed 保留剩余延迟。
这期间 worker 拿不到这个任务；投递失败时原任务会恢复原状。正被 worker 处理（reserved）的任务不能修改。
协议没有事务：如果在投递新任务和删除原任务之间连接中断，两个任务会同时存在，程序会提示。

## 安装

在 [Releases](../../releases) 页面下载对应系统的安装包。

| 系统 | 安装包 | 说明 |
|------|--------|------|
| macOS（Apple 芯片） | `bsm-<版本>-darwin-arm64.zip` | 解压后把程序拖到“应用程序”。程序没有经过公证：第一次打开时右键选择“打开”，或执行 `xattr -dr com.apple.quarantine "/Applications/Beanstalkd Manager.app"`。 |
| macOS（Intel） | `bsm-<版本>-darwin-amd64.zip` | 同上。 |
| Windows 10/11（x64） | `bsm-<版本>-windows-amd64.exe` | 使用 Windows 10/11 自带的 WebView2。程序没有签名，SmartScreen 可能会拦一次：点“更多信息 → 仍要运行”。 |
| Windows 11（ARM） | `bsm-<版本>-windows-arm64.exe` | 同上。 |
| Debian 12+ / Ubuntu 22.04+ | `beanstalkd-manager_<版本>_amd64.deb`<br>`beanstalkd-manager_<版本>_arm64.deb` | `sudo apt install ./beanstalkd-manager_<版本>_<架构>.deb` 会自动安装依赖并添加菜单项。卸载：`sudo apt remove beanstalkd-manager`。 |
| 其他 Linux | `bsm-<版本>-linux-amd64`<br>`bsm-<版本>-linux-arm64` | 单个可执行文件，需要 GTK 3、WebKit2GTK 4.1 和 glibc 2.34+。先执行一次 `chmod +x`。 |

## 配置

**在界面里**：点“连接”旁的 **+** 添加连接；鼠标移到连接上点铅笔图标可以编辑、复制或删除。
保存前可以先“测试连接”。编辑时密码留空表示不修改，已保存的密码不会显示在界面上。

![连接设置](docs/screenshots/conn-editor-zh-CN.png)

**在配置文件里**：连接保存在一个 YAML 文件中，也可以手动编辑（“打开配置文件”会用文本编辑器打开，
改完点“重新加载”）。程序只改写你修改的那一条，注释都会保留。第一次启动时会在下面的位置生成带说明的模板：

| 系统 | 位置 |
|------|------|
| macOS | `~/Library/Application Support/beanstalkd-manager/config.yaml` |
| Windows | `%AppData%\beanstalkd-manager\config.yaml` |
| Linux | `~/.config/beanstalkd-manager/config.yaml`（或 `$XDG_CONFIG_HOME/...`） |

设置环境变量 `BSM_CONFIG=/path/to/config.yaml` 可以改用其他文件。

```yaml
connections:
  - name: 本地
    host: 127.0.0.1

  - name: 生产队列
    host: 10.0.1.20            # 从跳板机访问的地址
    read_only: true
    ssh:
      host: jump.example.com
      user: deploy
      key_file: ~/.ssh/id_ed25519
```

| 字段 | 必填 | 说明 |
|------|------|------|
| `name` | 是 | 显示名称，不能重复 |
| `host` | 是 | beanstalkd 的主机名或 IP；配置了 `ssh` 时，填从跳板机访问的地址 |
| `port` | 否 | 默认 11300 |
| `read_only` | 否 | `true` 时禁止一切修改 |
| `ssh.host` | 用 `ssh` 时 | 跳板机地址 |
| `ssh.port` | 否 | 默认 22 |
| `ssh.user` | 用 `ssh` 时 | 登录用户 |
| `ssh.key_file` | 私钥文件登录时 | 私钥文件 |
| `ssh.passphrase` | 否 | `key_file` 的密码（私钥加密时填写） |
| `ssh.password` | 密码登录时 | 登录密码（也用于 keyboard-interactive 方式） |

登录方式由填写的字段决定，并且只使用这一种：

| 登录方式 | 字段 | 使用 |
|----------|------|------|
| SSH agent（默认） | `key_file` 和 `password` 都不填 | SSH agent 中的私钥，然后是 `~/.ssh/id_ed25519`、`id_ecdsa`、`id_rsa`（不带密码的）。终端里能直接 `ssh` 上跳板机时选这个 |
| 私钥文件 | `key_file`（及 `passphrase`） | 只用这个私钥 |
| 密码 | `password` | 只用密码 |

`key_file` 和 `password` 同时填写会报错。

未知字段会报错，像 `hots` 这样的拼写错误不会被悄悄忽略。界面偏好（主题、语言）保存在配置文件旁边的 `settings.json`。

### SSH 主机密钥

跳板机的主机密钥会和 `~/.ssh/known_hosts`、配置目录下程序自己的 `known_hosts` 核对。两处都没有记录时，
程序显示指纹让你核对（可以请运维在跳板机上执行 `ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub`），
确认后记入程序自己的文件。密钥和记录不一致时会直接拒绝；确认原因后，从 `known_hosts` 中删除旧记录即可。

> **安全提示**：密码和私钥密码以明文保存在配置文件中，只有当前用户可读（权限 0600）。尽量使用私钥和
> SSH agent，只需要查看的服务器设为 `read_only`，不要把配置文件提交到代码仓库。beanstalkd 本身没有认证
> 和加密：能连到它端口的人，可以做这个程序能做的所有事。

## 快捷键

| 操作 | 快捷键 |
|------|--------|
| 打开任务 | 单击 |
| 多选 / 连续选择 | Ctrl/⌘ + 单击、Shift + 单击、勾选框 |
| 全选列表中的任务 | Ctrl/⌘ + A |
| 删除所选 | Delete、⌘ + Backspace |
| 按 ID 查找 | Ctrl/⌘ + G |
| 打开/关闭控制台 | Ctrl/⌘ + \` |
| 收起/展开连接栏 | Ctrl/⌘ + B |
| 控制台历史命令 | 控制台中 ↑ / ↓ |
| 刷新 | F5、Ctrl/⌘ + R |
| 确认/关闭对话框，关闭任务详情 | Enter / Esc |

## 从源码构建

需要 Go 1.27+ 和 [Wails](https://wails.io) CLI v2.17.2。前端没有构建步骤：界面是普通的 HTML、CSS 和
JavaScript，内置了 Alpine.js，不需要 Node.js。

```sh
go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.2
wails dev                                   # 开发模式，修改后自动刷新
scripts/build.sh                            # 生成安装包到 dist/
```

- **macOS**：`scripts/build.sh darwin` 同时构建两种架构（需要 Xcode 命令行工具）。
- **Windows**：可以在 macOS 或 Linux 上交叉编译（`scripts/build.sh windows`）。
- **Linux**：需要 `libgtk-3-dev`、`libwebkit2gtk-4.1-dev`，并加上 `-tags webkit2_41`。

本机没有 Go 也可以：脚本会使用带完整工具链的 Docker 镜像，`scripts/dev.sh <命令>` 在镜像里执行任意命令，
在 Linux 上执行 `scripts/build.sh` 就会这样构建 Linux 和 Windows 安装包。macOS 安装包只能在 Mac 上构建；
GitHub Actions（[`.github/workflows/build.yml`](.github/workflows/build.yml)）在每次推送时构建全部安装包
（macOS、Windows、Linux 的 x86-64 和 ARM64 版本），打 `v*` 标签时自动发布 Release。

## 开发

```sh
scripts/test.sh                 # 全部测试：单元、集成、界面（在 Docker 里启动 beanstalkd 和 SSH 服务器）
scripts/dev.sh go test ./...    # 只跑单元测试
scripts/build.sh linux && scripts/gui-smoke.sh /tmp/shots   # 在 Xvfb 中运行真实程序并截图
```

目录结构见 [英文 README](README.md#development)。提交 PR 前请先阅读 [CONTRIBUTING.md](CONTRIBUTING.md)。

## 已知限制

- 任务列表是从估算的最新 ID 往前扫描得到的（见“任务是怎么列出来的”）。
- 编辑、移动和单个任务的 Bury 需要 beanstalkd 1.12 或更新版本（`reserve-job`），旧版本会返回 `UNKNOWN_COMMAND`。
- 每个连接只支持一个跳板机，不读取 `ProxyJump` 链和 `~/.ssh/config`；Windows 上不使用 SSH agent。
- 大任务：协议只能整个读取任务内容，所以任务列表每页最多读取约 4 MB 用于预览；任务详情每种格式最多显示 256 KB（128 KB 以内做语法高亮）；超过 1 MB 的任务不能在程序里编辑。完整内容可以保存到文件查看。

## 许可证

[MIT](LICENSE)。第三方组件及其许可证见 [THIRD_PARTY_NOTICES.txt](THIRD_PARTY_NOTICES.txt)。
