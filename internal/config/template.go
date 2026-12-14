package config

import (
	"strings"

	"github.com/cornyk/beanstalkd-manager/internal/i18n"
)

// TemplateFor returns the config template for lang. All examples are commented
// out, so a fresh template parses to an empty config.
func TemplateFor(lang string) string {
	h, ok := templateHeaders[i18n.Normalize(lang)]
	if !ok {
		h = templateHeaders[i18n.ZhCN]
	}
	return strings.TrimLeft(h, "\n") + templateExamples
}

var templateHeaders = map[string]string{
	i18n.ZhCN: `
# Beanstalkd 管理器配置文件
# 可以在界面中点击“连接”旁的 + 添加和编辑连接，也可以直接编辑本文件，
# 修改后在界面中点击“重新加载”即可生效。
# 本文件可能包含密码，请勿提交到代码仓库或发给他人。
#
# 字段说明：
#   name        显示名称，不能重复
#   host        beanstalkd 地址；经跳板机连接时，填写从跳板机访问的地址
#   port        可选，默认 11300
#   read_only   可选，true 时禁止投递、删除等所有修改操作
#   ssh         可选，经 SSH 跳板机连接：
#     host        跳板机地址
#     port        可选，默认 22
#     user        登录用户
#     登录方式三选一（按填写的字段决定）：
#       SSH agent  key_file 和 password 都不填：使用 SSH agent 中的私钥，
#                  以及 ~/.ssh/id_ed25519、id_ecdsa、id_rsa
#       私钥文件   key_file: ~/.ssh/xxx，私钥有密码时再填 passphrase
#       密码       password: "..."
# 首次连接跳板机时会显示主机指纹请你确认，确认后记录在本目录的 known_hosts 中。
`,
	i18n.ZhTW: `
# Beanstalkd 管理器設定檔
# 可以在介面中點擊「連線」旁的 + 新增和編輯連線，也可以直接編輯本檔案，
# 修改後在介面中點擊「重新載入」即可生效。
# 本檔案可能包含密碼，請勿提交到程式碼倉庫或傳給他人。
#
# 欄位說明：
#   name        顯示名稱，不可重複
#   host        beanstalkd 位址；經跳板機連線時，填寫從跳板機存取的位址
#   port        選填，預設 11300
#   read_only   選填，true 時禁止投遞、刪除等所有修改操作
#   ssh         選填，經 SSH 跳板機連線：
#     host        跳板機位址
#     port        選填，預設 22
#     user        登入使用者
#     登入方式三選一（依填寫的欄位決定）：
#       SSH agent  key_file 和 password 都不填：使用 SSH agent 中的私鑰，
#                  以及 ~/.ssh/id_ed25519、id_ecdsa、id_rsa
#       私鑰檔案   key_file: ~/.ssh/xxx，私鑰有密碼時再填 passphrase
#       密碼       password: "..."
# 首次連線跳板機時會顯示主機指紋請你確認，確認後記錄在本目錄的 known_hosts 中。
`,
	i18n.En: `
# Beanstalkd Manager configuration
# Add and edit connections in the app (the + next to "Connections"), or edit
# this file and click "Reload" in the app to apply.
# This file may contain passwords. Do not commit or share it.
#
# Fields:
#   name        display name, must be unique
#   host        beanstalkd address; through a jump host, the address as seen from the jump host
#   port        optional, default 11300
#   read_only   optional; true blocks every change (put, delete, kick, ...)
#   ssh         optional, connect through an SSH jump host:
#     host        jump host address
#     port        optional, default 22
#     user        login user
#     one of three login methods, chosen by the fields you set:
#       SSH agent  neither key_file nor password: the keys of the SSH agent,
#                  and ~/.ssh/id_ed25519, id_ecdsa, id_rsa
#       key file   key_file: ~/.ssh/xxx, plus passphrase if the key is encrypted
#       password   password: "..."
# The first connection to a jump host shows its key fingerprint for you to confirm;
# confirmed keys are kept in known_hosts in this folder.
`,
}

const templateExamples = `
connections:
  # - name: Local
  #   host: 127.0.0.1

  # - name: Production
  #   host: 10.0.1.20
  #   read_only: true
  #   ssh:
  #     host: jump.example.com
  #     user: deploy
  #     key_file: ~/.ssh/id_ed25519
`
