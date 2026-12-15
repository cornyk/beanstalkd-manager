// Package i18n translates backend messages (errors, dialog titles, …).
// UI strings live in frontend/i18n.js; both sides use the same language codes.
package i18n

import (
	"fmt"
	"strings"
	"sync/atomic"
)

// Supported languages.
const (
	ZhCN = "zh-CN"
	ZhTW = "zh-TW"
	En   = "en"
)

// Languages lists the supported languages.
var Languages = []string{ZhCN, ZhTW, En}

var current atomic.Value

func init() { current.Store(ZhCN) }

// Normalize maps a system or user language tag to a supported language.
// Traditional Chinese regions map to zh-TW, other Chinese to zh-CN, the rest to en.
func Normalize(lang string) string {
	l := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(lang), "_", "-"))
	switch {
	case l == "":
		return ""
	case strings.HasPrefix(l, "zh-tw"), strings.HasPrefix(l, "zh-hk"), strings.HasPrefix(l, "zh-mo"), strings.HasPrefix(l, "zh-hant"):
		return ZhTW
	case strings.HasPrefix(l, "zh"):
		return ZhCN
	default:
		return En
	}
}

// Set switches the current language. Empty input is ignored.
func Set(lang string) {
	if n := Normalize(lang); n != "" {
		current.Store(n)
	}
}

// Current returns the current language.
func Current() string { return current.Load().(string) }

// T returns the message for key in the current language, formatted with args.
// It falls back to Simplified Chinese and then to the key itself.
func T(key string, args ...any) string {
	m, ok := messages[key]
	if !ok {
		return key
	}
	s := m[Current()]
	if s == "" {
		s = m[ZhCN]
	}
	if len(args) > 0 {
		return fmt.Sprintf(s, args...)
	}
	return s
}

// Errorf returns a translated error. The last error argument, if any, is
// wrapped so errors.Is / errors.As keep working.
func Errorf(key string, args ...any) error {
	msg := T(key, args...)
	for i := len(args) - 1; i >= 0; i-- {
		if err, ok := args[i].(error); ok {
			return &wrapped{msg: msg, err: err}
		}
	}
	return &wrapped{msg: msg}
}

type wrapped struct {
	msg string
	err error
}

func (w *wrapped) Error() string { return w.msg }
func (w *wrapped) Unwrap() error { return w.err }

type msg = map[string]string

var messages = map[string]msg{
	// Config
	"cfg.parse":           {ZhCN: "配置文件格式错误: %v", ZhTW: "設定檔格式錯誤: %v", En: "Invalid config file: %v"},
	"cfg.unknownfield":    {ZhCN: "第 %s 行：未知字段 %s", ZhTW: "第 %s 行：未知欄位 %s", En: "line %s: unknown field %s"},
	"cfg.nth":             {ZhCN: "第 %d 个连接", ZhTW: "第 %d 個連線", En: "connection #%d"},
	"cfg.dup":             {ZhCN: "连接名称重复: %s", ZhTW: "連線名稱重複: %s", En: "Duplicate connection name: %s"},
	"cfg.notfound":        {ZhCN: "连接不存在: %s", ZhTW: "連線不存在: %s", En: "Connection not found: %s"},
	"cfg.noname":          {ZhCN: "缺少 name", ZhTW: "缺少 name", En: "missing name"},
	"cfg.nohost":          {ZhCN: "缺少 %s", ZhTW: "缺少 %s", En: "missing %s"},
	"cfg.badhost":         {ZhCN: "%s 只填主机名或 IP，不要带协议、路径或端口: %q", ZhTW: "%s 只填主機名稱或 IP，不要帶協定、路徑或連接埠: %q", En: "%s must be a host name or IP, without scheme, path or port: %q"},
	"cfg.badport":         {ZhCN: "%s 需要在 1 到 65535 之间: %d", ZhTW: "%s 需介於 1 到 65535 之間: %d", En: "%s must be between 1 and 65535: %d"},
	"cfg.badporttext":     {ZhCN: "%s 需要是数字: %q", ZhTW: "%s 必須是數字: %q", En: "%s must be a number: %q"},
	"cfg.nouser":          {ZhCN: "缺少 ssh.user", ZhTW: "缺少 ssh.user", En: "missing ssh.user"},
	"cfg.authboth":        {ZhCN: "ssh 中 password 和 key_file 只能填一个：用密码登录就删掉 key_file，用私钥登录就删掉 password", ZhTW: "ssh 中 password 和 key_file 只能填一個：用密碼登入就刪掉 key_file，用私鑰登入就刪掉 password", En: "ssh: set either password or key_file, not both (remove key_file for password login, password for key login)"},
	"cfg.passphrasenokey": {ZhCN: "ssh.passphrase 是私钥文件的密码，需要同时填写 ssh.key_file", ZhTW: "ssh.passphrase 是私鑰檔案的密碼，需要同時填寫 ssh.key_file", En: "ssh.passphrase is the passphrase of ssh.key_file, which is missing"},
	"cfg.nopassword":      {ZhCN: "缺少 ssh.password（密码登录）", ZhTW: "缺少 ssh.password（密碼登入）", En: "missing ssh.password (password login)"},
	"cfg.nokeyfile":       {ZhCN: "缺少 ssh.key_file（私钥文件登录）", ZhTW: "缺少 ssh.key_file（私鑰檔案登入）", En: "missing ssh.key_file (key file login)"},
	"cfg.badauth":         {ZhCN: "未知的登录方式 %q", ZhTW: "未知的登入方式 %q", En: "unknown login method %q"},
	"cfg.write":           {ZhCN: "保存配置文件失败: %v", ZhTW: "儲存設定檔失敗: %v", En: "Failed to save the config file: %v"},
	"cfg.broken":          {ZhCN: "配置文件当前有错误，请先在文本编辑器中修正: %v", ZhTW: "設定檔目前有錯誤，請先在文字編輯器中修正: %v", En: "The config file has errors; fix it in a text editor first: %v"},
	"cfg.pathunknown":     {ZhCN: "配置文件路径未知", ZhTW: "設定檔路徑未知", En: "Config file path is unknown"},
	"cfg.notloaded":       {ZhCN: "配置尚未加载", ZhTW: "設定尚未載入", En: "Config not loaded"},
	"cfg.templatefail":    {ZhCN: "创建配置模板失败: %v", ZhTW: "建立設定範本失敗: %v", En: "Failed to create config template: %v"},
	"cfg.settingsfail":    {ZhCN: "保存设置失败: %v", ZhTW: "儲存設定失敗: %v", En: "Failed to save settings: %v"},

	// Connecting
	"net.refused":       {ZhCN: "无法连接到 %s：连接被拒绝，请检查地址、端口以及 beanstalkd 是否在运行", ZhTW: "無法連線到 %s：連線被拒絕，請檢查位址、連接埠以及 beanstalkd 是否在執行", En: "Cannot connect to %s: connection refused; check the address, the port and that beanstalkd is running"},
	"net.timeout":       {ZhCN: "连接 %s 超时，请检查地址和网络", ZhTW: "連線 %s 逾時，請檢查位址與網路", En: "Connecting to %s timed out; check the address and network"},
	"net.dns":           {ZhCN: "无法解析主机名 %s", ZhTW: "無法解析主機名稱 %s", En: "Cannot resolve host name %s"},
	"net.other":         {ZhCN: "无法连接到 %s: %v", ZhTW: "無法連線到 %s: %v", En: "Cannot connect to %s: %v"},
	"net.lost":          {ZhCN: "与服务器的连接已断开: %v", ZhTW: "與伺服器的連線已中斷: %v", En: "Lost the connection to the server: %v"},
	"ssh.auth.password": {ZhCN: "跳板机 %s 登录失败：用户名或密码不正确", ZhTW: "跳板機 %s 登入失敗：使用者名稱或密碼不正確", En: "Login to jump host %s failed: wrong user or password"},
	"ssh.auth.key":      {ZhCN: "跳板机 %s 登录失败：不接受这个私钥（或用户名不对）。请确认对应的公钥已加入跳板机的 authorized_keys", ZhTW: "跳板機 %s 登入失敗：不接受這個私鑰（或使用者名稱不對）。請確認對應的公鑰已加入跳板機的 authorized_keys", En: "Login to jump host %s failed: it does not accept this key (or the user is wrong). Check that the public key is in the jump host's authorized_keys"},
	"ssh.auth.agent":    {ZhCN: "跳板机 %s 登录失败：不接受 SSH agent 和 ~/.ssh 默认私钥中的任何一个（或用户名不对）。可以用 ssh-add -l 查看 agent 里的私钥，或改用私钥文件、密码登录", ZhTW: "跳板機 %s 登入失敗：不接受 SSH agent 和 ~/.ssh 預設私鑰中的任何一個（或使用者名稱不對）。可以用 ssh-add -l 查看 agent 裡的私鑰，或改用私鑰檔案、密碼登入", En: "Login to jump host %s failed: it accepts none of the SSH agent's keys or the default keys in ~/.ssh (or the user is wrong). List the agent's keys with ssh-add -l, or log in with a key file or a password"},
	"ssh.noauth":        {ZhCN: "所选登录方式缺少私钥文件或密码", ZhTW: "所選登入方式缺少私鑰檔案或密碼", En: "The chosen login method needs a key file or a password"},
	"ssh.noagent":       {ZhCN: "没有可用的 SSH agent 私钥：agent 没有运行或其中没有私钥，~/.ssh 下也没有可直接使用的默认私钥。请先执行 ssh-add 添加私钥，或改用私钥文件、密码登录", ZhTW: "沒有可用的 SSH agent 私鑰：agent 沒有執行或其中沒有私鑰，~/.ssh 下也沒有可直接使用的預設私鑰。請先執行 ssh-add 加入私鑰，或改用私鑰檔案、密碼登入", En: "No SSH agent keys: the agent is not running or holds no keys, and ~/.ssh has no default key usable without a passphrase. Add a key with ssh-add, or log in with a key file or a password"},
	"ssh.passphrase":    {ZhCN: "私钥有密码保护，请填写私钥密码", ZhTW: "私鑰有密碼保護，請填寫私鑰密碼", En: "The private key is encrypted; enter its passphrase"},
	"ssh.keyfile":       {ZhCN: "无法读取私钥 %s: %v", ZhTW: "無法讀取私鑰 %s: %v", En: "Cannot read the private key %s: %v"},
	"ssh.changed":       {ZhCN: "跳板机 %s 的主机密钥和之前记录的不一致（现在是 %s %s）。可能是服务器重装，也可能是有人冒充。确认是服务器更换了密钥后，请从 known_hosts 中删除旧记录再连接", ZhTW: "跳板機 %s 的主機金鑰和先前記錄的不一致（現在是 %s %s）。可能是伺服器重裝，也可能是有人冒充。確認是伺服器更換了金鑰後，請從 known_hosts 中刪除舊記錄再連線", En: "The host key of jump host %s differs from the recorded one (now %s %s). The server may have been reinstalled, or someone may be impersonating it. If you are sure the key changed legitimately, remove the old entry from known_hosts and connect again"},
	"ssh.unknownkey":    {ZhCN: "尚未确认跳板机 %s 的主机密钥", ZhTW: "尚未確認跳板機 %s 的主機金鑰", En: "The host key of jump host %s has not been confirmed"},
	"ssh.keymismatch":   {ZhCN: "跳板机的主机密钥在确认期间发生了变化，请重新连接", ZhTW: "跳板機的主機金鑰在確認期間發生了變化，請重新連線", En: "The jump host key changed while you were confirming it; connect again"},
	"ssh.target":        {ZhCN: "跳板机无法连接到 beanstalkd %s: %v", ZhTW: "跳板機無法連線到 beanstalkd %s: %v", En: "The jump host cannot reach beanstalkd at %s: %v"},
	"ssh.closed":        {ZhCN: "跳板机 %s 在登录前断开了连接。可能是登录失败次数过多被暂时限制，或 sshd 不允许这个用户或来源地址，请稍后再试或联系运维", ZhTW: "跳板機 %s 在登入前中斷了連線。可能是登入失敗次數過多被暫時限制，或 sshd 不允許這個使用者或來源位址，請稍後再試或聯絡維運", En: "Jump host %s closed the connection before login. It may be temporarily blocking you after failed logins, or not allow this user or source address; try again later or ask your ops team"},
	"ssh.jump":          {ZhCN: "无法连接到跳板机 %s: %v", ZhTW: "無法連線到跳板機 %s: %v", En: "Cannot connect to jump host %s: %v"},

	// beanstalkd replies
	"bs.notfound":    {ZhCN: "任务 %d 不存在（可能已被删除或被 worker 取走）", ZhTW: "任務 %d 不存在（可能已被刪除或被 worker 取走）", En: "Job %d does not exist (deleted, or taken by a worker)"},
	"bs.reserved":    {ZhCN: "任务 %d 正在被 worker 处理（reserved），暂时不能修改", ZhTW: "任務 %d 正在被 worker 處理（reserved），暫時不能修改", En: "Job %d is being processed by a worker (reserved) and cannot be changed now"},
	"bs.badtube":     {ZhCN: "tube 名称不合法: %q（只能用字母、数字和 - + / ; . $ _ ( )，不能以 - 开头，最长 200 个字符）", ZhTW: "tube 名稱不合法: %q（只能用字母、數字和 - + / ; . $ _ ( )，不能以 - 開頭，最長 200 個字元）", En: "Invalid tube name %q (letters, digits and - + / ; . $ _ ( ) only, not starting with -, at most 200 characters)"},
	"bs.toobig":      {ZhCN: "任务内容超过了服务器允许的最大长度（max-job-size）", ZhTW: "任務內容超過了伺服器允許的最大長度（max-job-size）", En: "The job body exceeds the server's max-job-size"},
	"bs.draining":    {ZhCN: "服务器处于 drain 模式，不接受新任务", ZhTW: "伺服器處於 drain 模式，不接受新任務", En: "The server is draining and does not accept new jobs"},
	"bs.server":      {ZhCN: "服务器返回错误: %s", ZhTW: "伺服器回傳錯誤: %s", En: "Server error: %s"},
	"bs.needs112":    {ZhCN: "服务器不支持 reserve-job 命令：编辑、移动和单个任务的 Bury 需要 beanstalkd 1.12 或更新版本", ZhTW: "伺服器不支援 reserve-job 命令：編輯、移動和單個任務的 Bury 需要 beanstalkd 1.12 或更新版本", En: "The server does not support reserve-job: editing, moving and burying a single job need beanstalkd 1.12 or newer"},
	"bs.notkickable": {ZhCN: "任务 %d 已经是 %s 状态，不需要 Kick", ZhTW: "任務 %d 已經是 %s 狀態，不需要 Kick", En: "Job %d is %s; only buried and delayed jobs can be kicked"},
	"bs.timedout":    {ZhCN: "在等待时间内没有可取出的任务", ZhTW: "在等待時間內沒有可取出的任務", En: "No job became available within the timeout"},
	"bs.deadline":    {ZhCN: "已取出的任务即将超过 TTR，请尽快处理（DEADLINE_SOON）", ZhTW: "已取出的任務即將超過 TTR，請盡快處理（DEADLINE_SOON）", En: "A reserved job is about to exceed its TTR (DEADLINE_SOON)"},
	"bs.lastwatch":   {ZhCN: "不能取消关注最后一个 tube", ZhTW: "不能取消關注最後一個 tube", En: "Cannot ignore the last watched tube"},
	"bs.partial":     {ZhCN: "新任务 %d 已创建，但删除原任务 %d 失败，现在两个任务同时存在: %v", ZhTW: "新任務 %d 已建立，但刪除原任務 %d 失敗，現在兩個任務同時存在: %v", En: "New job %d was created, but deleting job %d failed; both exist now: %v"},

	// App layer
	"app.readonly":      {ZhCN: "连接“%s”是只读模式，不能修改", ZhTW: "連線「%s」是唯讀模式，不能修改", En: "Connection \"%s\" is read-only"},
	"app.connbusy":      {ZhCN: "这个连接上还有导入、导出等操作在运行，请等它结束或先取消", ZhTW: "這個連線上還有匯入、匯出等操作在執行，請等它結束或先取消", En: "An operation such as an import or export is still running on this connection; wait for it or cancel it first"},
	"app.notconnected":  {ZhCN: "尚未连接到“%s”", ZhTW: "尚未連線到「%s」", En: "Not connected to \"%s\""},
	"app.badbody":       {ZhCN: "内容不是有效的 %s: %v", ZhTW: "內容不是有效的 %s: %v", En: "The body is not valid %s: %v"},
	"app.badencoding":   {ZhCN: "未知的内容编码 %q", ZhTW: "未知的內容編碼 %q", En: "Unknown body encoding %q"},
	"app.badstate":      {ZhCN: "未知的任务状态 %q", ZhTW: "未知的任務狀態 %q", En: "Unknown job state %q"},
	"app.badnumber":     {ZhCN: "%s 超出范围: %d", ZhTW: "%s 超出範圍: %d", En: "%s is out of range: %d"},
	"app.importline":    {ZhCN: "第 %d 行: %v", ZhTW: "第 %d 行: %v", En: "line %d: %v"},
	"app.importempty":   {ZhCN: "文件中没有任务", ZhTW: "檔案中沒有任務", En: "The file contains no jobs"},
	"app.consolebusy":   {ZhCN: "上一条命令还在执行", ZhTW: "上一條命令還在執行", En: "The previous command is still running"},
	"app.consoleput":    {ZhCN: "put 命令的内容请写在下方的内容框里，命令行只写 put <优先级> <延迟> <TTR>", ZhTW: "put 命令的內容請寫在下方的內容框裡，命令列只寫 put <優先權> <延遲> <TTR>", En: "Write the body of put in the body box; the command line is just put <pri> <delay> <ttr>"},
	"app.consolecancel": {ZhCN: "已取消。控制台连接已关闭，它取出的任务已回到 ready；下一条命令会使用新的连接（use 和 watch 恢复为 default）", ZhTW: "已取消。主控台連線已關閉，它取出的任務已回到 ready；下一條命令會使用新的連線（use 和 watch 恢復為 default）", En: "Cancelled. The console connection was closed and the jobs it had reserved went back to ready; the next command uses a new connection (use and watch are back to default)"},
	"app.consolero":     {ZhCN: "只读连接的控制台只能执行查看类命令（peek、stats、list）", ZhTW: "唯讀連線的主控台只能執行查看類命令（peek、stats、list）", En: "The console of a read-only connection only runs viewing commands (peek, stats, list)"},
	"dlg.export":        {ZhCN: "导出任务", ZhTW: "匯出任務", En: "Export jobs"},
	"dlg.import":        {ZhCN: "选择要导入的任务文件", ZhTW: "選擇要匯入的任務檔案", En: "Choose a job file to import"},
	"dlg.jsonl":         {ZhCN: "任务文件 (*.jsonl)", ZhTW: "任務檔案 (*.jsonl)", En: "Job files (*.jsonl)"},
	"dlg.savebody":      {ZhCN: "保存任务内容", ZhTW: "儲存任務內容", En: "Save job body"},

	"app.title": {ZhCN: "Beanstalkd 管理器", ZhTW: "Beanstalkd 管理器", En: "Beanstalkd Manager"},

	// macOS menu
	"menu.edit": {ZhCN: "编辑", ZhTW: "編輯", En: "Edit"},
}
