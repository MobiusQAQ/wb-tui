package tui

import (
	"path/filepath"
	"strings"
)

type SlashCommand struct {
	Name        string
	Aliases     []string
	Description string
	Hint        string
}

var SlashCommands = []SlashCommand{
	{Name: "/model", Aliases: []string{"/m"}, Description: "切换模型（实时扫描服务端模型）", Hint: "[model_id|alias]"},
	{Name: "/effort", Aliases: []string{"/reasoning"}, Description: "切换思考深度（minimal/low/medium/high/xhigh/max/off）", Hint: "[level]"},
	{Name: "/approval", Description: "设置工具审批策略（ask/auto-edit/full-auto/turbo/strict）", Hint: "[policy]"},
	{Name: "/mode", Description: "切换运行模式（default Agent / plan 只读规划）", Hint: "[default|plan]"},
	{Name: "/sessions", Aliases: []string{"/resume", "/r"}, Description: "浏览并恢复历史会话", Hint: ""},
	{Name: "/new", Description: "新建空白会话", Hint: ""},
	{Name: "/login", Description: "登录 WorkBuddy（浏览器链接 / API Key，适配 SSH）", Hint: "[api-key]"},
	{Name: "/logout", Description: "退出登录并清除本地凭据", Hint: ""},
	{Name: "/status", Description: "查看登录账号、接口地址与 WBIPC 状态", Hint: ""},
	{Name: "/attach", Description: "附加文本或图片文件到下一条消息（clear 清空）", Hint: "<path|clear>"},
	{Name: "/diff", Description: "查看当前 Git 工作区变更摘要", Hint: ""},
	{Name: "/undo", Description: "回滚上一次 write_file 修改的文件", Hint: ""},
	{Name: "/compact", Aliases: []string{"/compress"}, Description: "压缩上下文（总结旧对话并释放上下文窗口）", Hint: ""},
	{Name: "/budget", Description: "查看/设置单次请求的上下文预算（tokens，off 关闭）", Hint: "[tokens|off]"},
	{Name: "/thinking", Description: "展开/折叠模型思考过程（快捷键 Ctrl+T）", Hint: ""},
	{Name: "/tools", Description: "切换详细/精简工具输出（快捷键 Ctrl+O）", Hint: ""},
	{Name: "/mouse", Description: "开关鼠标滚轮捕获（关闭后可直接在 SSH 终端划词复制，Ctrl+M）", Hint: ""},
	{Name: "/theme", Description: "切换深色/浅色主题", Hint: ""},
	{Name: "/clear", Description: "清空屏幕显示记录", Hint: ""},
	{Name: "/help", Aliases: []string{"/?"}, Description: "显示快捷键与命令帮助", Hint: ""},
	{Name: "/quit", Aliases: []string{"/exit", "/q"}, Description: "退出 WorkBuddy TUI", Hint: ""},
}

func MatchSlashCommands(prefix string) []SlashCommand {
	q := strings.ToLower(strings.TrimSpace(prefix))
	if q == "" || !strings.HasPrefix(q, "/") {
		return nil
	}
	if idx := strings.IndexByte(q, ' '); idx >= 0 {
		q = q[:idx]
	}
	var out []SlashCommand
	for _, cmd := range SlashCommands {
		if strings.HasPrefix(cmd.Name, q) {
			out = append(out, cmd)
			continue
		}
		for _, a := range cmd.Aliases {
			if strings.HasPrefix(a, q) {
				out = append(out, cmd)
				break
			}
		}
	}
	return out
}

func MatchWorkspaceFiles(files []string, query string, maxResults int) []string {
	if maxResults <= 0 {
		maxResults = 8
	}
	q := strings.ToLower(strings.TrimSpace(query))
	var exactPrefix, substr, baseMatch []string
	for _, f := range files {
		lf := strings.ToLower(f)
		base := strings.ToLower(filepath.Base(f))
		if q == "" {
			exactPrefix = append(exactPrefix, f)
		} else if strings.HasPrefix(base, q) {
			baseMatch = append(baseMatch, f)
		} else if strings.HasPrefix(lf, q) {
			exactPrefix = append(exactPrefix, f)
		} else if strings.Contains(lf, q) {
			substr = append(substr, f)
		}
	}
	var out []string
	appendCap := func(list []string) {
		for _, item := range list {
			if len(out) >= maxResults {
				return
			}
			out = append(out, item)
		}
	}
	appendCap(baseMatch)
	appendCap(exactPrefix)
	appendCap(substr)
	return out
}
