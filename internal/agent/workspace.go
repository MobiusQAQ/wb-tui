package agent

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

type WorkspaceInfo struct {
	Root                  string
	Name                  string
	OS                    string
	Shell                 string
	IsGitWorkspace        bool
	Branch                string
	AdditionalDirectories []string
}

func NormalizeDir(value string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return ""
	}
	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return filepath.Clean(trimmed)
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return filepath.Clean(real)
	}
	return filepath.Clean(abs)
}

func CollectRoots(cwd string, additional []string) []string {
	var roots []string
	push := func(raw string) {
		dir := NormalizeDir(raw)
		if dir == "" {
			return
		}
		for _, existing := range roots {
			if samePath(existing, dir) {
				return
			}
		}
		roots = append(roots, dir)
	}
	push(cwd)
	for _, item := range additional {
		push(item)
	}
	return roots
}

func samePath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

// ResolvePath resolves target to an absolute path for tool execution.
// PolicyTurbo intentionally bypasses the workspace boundary: any path on the
// local filesystem becomes reachable. Every other policy stays inside roots.
func ResolvePath(roots []string, target string, policy ApprovalPolicy) string {
	if policy == PolicyTurbo {
		return resolveAbsolutePath(roots, target)
	}
	return PathWithinRoots(roots, target)
}

// resolveAbsolutePath expands target relative to the first root (the cwd) and
// follows symlinks, but performs no containment check.
func resolveAbsolutePath(roots []string, target string) string {
	t := strings.TrimSpace(target)
	if t == "" {
		t = "."
	}
	var resolved string
	if filepath.IsAbs(t) {
		resolved = filepath.Clean(t)
	} else {
		base := "."
		for _, r := range roots {
			if r != "" {
				base = r
				break
			}
		}
		resolved = filepath.Clean(filepath.Join(base, t))
	}
	if real, err := filepath.EvalSymlinks(resolved); err == nil {
		return filepath.Clean(real)
	}
	parent := filepath.Dir(resolved)
	if realParent, err := filepath.EvalSymlinks(parent); err == nil {
		return filepath.Clean(filepath.Join(realParent, filepath.Base(resolved)))
	}
	return resolved
}

func PathWithinRoots(roots []string, target string) string {
	var list []string
	for _, r := range roots {
		if r != "" {
			list = append(list, r)
		}
	}
	if len(list) == 0 {
		return ""
	}
	t := strings.TrimSpace(target)
	if t == "" {
		t = "."
	}
	var resolved string
	if filepath.IsAbs(t) {
		resolved = filepath.Clean(t)
	} else {
		resolved = filepath.Clean(filepath.Join(list[0], t))
	}
	if real, err := filepath.EvalSymlinks(resolved); err == nil {
		resolved = filepath.Clean(real)
	} else {
		// A dangling symlink cannot be resolved, but the kernel still follows it
		// on open/write: `ln -s /outside/secret ws/pwn` plus write_file("pwn")
		// used to look inside the workspace while creating the file outside it.
		if fi, lerr := os.Lstat(resolved); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
			return ""
		}
		parent := filepath.Dir(resolved)
		if realParent, err := filepath.EvalSymlinks(parent); err == nil {
			resolved = filepath.Clean(filepath.Join(realParent, filepath.Base(resolved)))
		}
	}
	for _, root := range list {
		normRoot := NormalizeDir(root)
		if normRoot == "" {
			continue
		}
		rel, err := filepath.Rel(normRoot, resolved)
		if err != nil {
			continue
		}
		if runtime.GOOS == "windows" {
			if !strings.EqualFold(filepath.VolumeName(normRoot), filepath.VolumeName(resolved)) {
				continue
			}
		}
		if rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)) {
			return resolved
		}
	}
	return ""
}

func gitInfo(dir string) (bool, string) {
	gitPath := filepath.Join(dir, ".git")
	st, err := os.Stat(gitPath)
	if err != nil {
		return false, ""
	}
	if !st.IsDir() {
		return true, ""
	}
	headBytes, err := os.ReadFile(filepath.Join(gitPath, "HEAD"))
	if err != nil {
		return true, ""
	}
	head := strings.TrimSpace(string(headBytes))
	if strings.HasPrefix(head, "ref: refs/heads/") {
		return true, strings.TrimPrefix(head, "ref: refs/heads/")
	}
	if r := []rune(head); len(r) > 12 {
		return true, string(r[:12])
	}
	return true, head
}

func DefaultShell() string {
	if runtime.GOOS == "windows" {
		return "powershell"
	}
	if sh := os.Getenv("SHELL"); sh != "" {
		return sh
	}
	return "bash"
}

func GetWorkspaceInfo(roots []string) WorkspaceInfo {
	var list []string
	for _, r := range roots {
		if r != "" {
			list = append(list, r)
		}
	}
	var root string
	if len(list) > 0 {
		root = list[0]
	}
	isGit, branch := false, ""
	if root != "" {
		isGit, branch = gitInfo(root)
	}
	var add []string
	if len(list) > 1 {
		add = list[1:]
	}
	name := ""
	if root != "" {
		name = filepath.Base(root)
	}
	return WorkspaceInfo{
		Root:                  root,
		Name:                  name,
		OS:                    runtime.GOOS,
		Shell:                 DefaultShell(),
		IsGitWorkspace:        isGit,
		Branch:                branch,
		AdditionalDirectories: add,
	}
}

func topLevelEntries(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []string{"(无法读取: " + err.Error() + ")"}
	}
	var out []string
	for _, e := range entries {
		name := e.Name()
		if name == ".git" || name == "node_modules" {
			continue
		}
		prefix := "f "
		if e.IsDir() {
			prefix = "d "
		}
		out = append(out, prefix+name)
		if len(out) >= 40 {
			break
		}
	}
	return out
}

func projectNotes(dir string) string {
	for _, name := range []string{"AGENTS.md", "CODEBUDDY.md", "WORKBUDDY.md"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		txt := strings.TrimSpace(string(data))
		if txt == "" {
			continue
		}
		runes := []rune(txt)
		if len(runes) > 8000 {
			txt = string(runes[:8000]) + "\n…"
		}
		return name + "：\n" + txt
	}
	return ""
}

// IsSensitivePath blocks reading/writing credential stores and secret files via model tools.
func IsSensitivePath(absPath string) (bool, string) {
	if os.Getenv("WORKBUDDY_ALLOW_SENSITIVE") == "1" {
		return false, ""
	}
	norm := strings.ToLower(filepath.ToSlash(filepath.Clean(absPath)))
	base := strings.ToLower(filepath.Base(absPath))

	blockedSegments := []string{
		"/.workbuddy-cli/auth.json",
		"/.workbuddy/wbipc/",
		"/.ssh/",
		"/.gnupg/",
		"/.aws/credentials",
		"/.aws/config",
		"/.kube/config",
		"/.docker/config.json",
	}
	for _, seg := range blockedSegments {
		if strings.Contains(norm, seg) || strings.HasSuffix(norm, strings.TrimSuffix(seg, "/")) {
			return true, "安全策略拒绝访问凭据路径 (" + strings.Trim(seg, "/") + ")"
		}
	}

	blockedNames := map[string]bool{
		".netrc":           true,
		"_netrc":           true,
		".git-credentials": true,
		".npmrc":           true,
		".pypirc":          true,
		"id_rsa":           true,
		"id_ed25519":       true,
		"id_ecdsa":         true,
		"id_dsa":           true,
	}
	if blockedNames[base] {
		return true, "安全策略拒绝访问凭据文件 (" + base + ")"
	}

	if base == ".env" || (strings.HasPrefix(base, ".env.") &&
		base != ".env.example" && base != ".env.sample" && base != ".env.template" && base != ".env.dist") {
		return true, "安全策略拒绝访问环境密钥文件 (" + base + ")"
	}

	for _, ext := range []string{".pem", ".key", ".p12", ".pfx", ".jks", ".keystore"} {
		if strings.HasSuffix(base, ext) {
			return true, "安全策略拒绝访问密钥/证书文件 (*" + ext + ")"
		}
	}
	return false, ""
}

func WorkspaceBrief(roots []string) string {
	info := GetWorkspaceInfo(roots)
	home, _ := os.UserHomeDir()
	home = NormalizeDir(home)

	lines := []string{
		"工作空间与 WorkBuddy 桌面端相同：这次会话的目录就是项目目录。读文件、改文件、跑命令都在这里。",
		"引用文件时写绝对路径。位置已经在下面，不要再执行命令去找工作空间。",
		"你只能使用 read_file、list_dir、write_file、bash。用户消息里的 preview、delegate、html_preview 等名字不是你的工具。",
		"系统：" + info.OS,
		"Shell：" + info.Shell,
	}
	if info.OS == "windows" {
		lines = append(lines, "注意：当前运行在 Windows 系统上，bash 工具实际通过 PowerShell 执行命令，请使用 PowerShell 兼容语法与路径。")
	}
	if info.Root == "" {
		lines = append(lines, "这次没有收到工作空间路径。先向用户确认目录，不要扫描磁盘。")
		return strings.Join(lines, "\n")
	}
	lines = append(lines, "路径："+info.Root, "名称："+info.Name)
	if _, err := os.Stat(info.Root); err != nil {
		lines = append(lines, "这个工作目录不存在或不可访问。先告诉用户，不要换到别的目录继续做。")
		return strings.Join(lines, "\n")
	}
	if home != "" && samePath(info.Root, home) {
		lines = append(lines, "这个目录是用户主目录，不是一个项目。先确认要处理的项目路径，不要遍历主目录。")
	}
	if info.IsGitWorkspace {
		gitLine := "Git：是"
		if info.Branch != "" {
			gitLine += "，分支 " + info.Branch
		}
		lines = append(lines, gitLine)
	} else {
		lines = append(lines, "Git：否")
	}
	if home == "" || !samePath(info.Root, home) {
		top := topLevelEntries(info.Root)
		lines = append(lines, "顶层：")
		if len(top) > 0 {
			lines = append(lines, strings.Join(top, "\n"))
		} else {
			lines = append(lines, "(空目录)")
		}
		if notes := projectNotes(info.Root); notes != "" {
			lines = append(lines, notes)
		}
	}
	if len(info.AdditionalDirectories) > 0 {
		lines = append(lines, "其他已放行目录：")
		for _, dir := range info.AdditionalDirectories {
			lines = append(lines, "- "+dir)
		}
	}
	lines = append(lines, "路径只供你定位文件。不要主动说出工作空间路径，用户询问目录时再回答。")
	return strings.Join(lines, "\n")
}

var skipDirs = []string{".git", "node_modules", "dist", "build", "target", ".next", ".venv", "__pycache__"}

func ListWorkspaceFiles(root string, maxFiles int) []string {
	if root == "" {
		return nil
	}
	if maxFiles <= 0 {
		maxFiles = 400
	}
	var files []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			if p != root && (slices.Contains(skipDirs, name) || (strings.HasPrefix(name, ".") && name != ".github")) {
				return filepath.SkipDir
			}
			return nil
		}
		if blocked, _ := IsSensitivePath(p); blocked {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return nil
		}
		files = append(files, filepath.ToSlash(rel))
		if len(files) >= maxFiles {
			return fs.SkipAll
		}
		return nil
	})
	return files
}
