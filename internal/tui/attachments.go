package tui

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/MobiusQAQ/wb-tui/internal/agent"
)

const (
	maxTextAttachBytes  = 32 * 1024
	maxImageAttachBytes = 4 * 1024 * 1024
)

var atMentionRe = regexp.MustCompile(`(?:^|\s)@([^\s,;:"'<>()]+)`)

var imageMimeByExt = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".webp": "image/webp",
	".gif":  "image/gif",
}

func isLikelyBinary(data []byte) bool {
	sample := data
	if len(sample) > 8192 {
		sample = sample[:8192]
	}
	return bytes.IndexByte(sample, 0) >= 0
}

// ResolveAttachments expands @file mentions and queued /attach paths into text/image parts.
func ResolveAttachments(rawText string, queued []string, roots []string, supportsImages bool) (any, []string, []string) {
	seen := map[string]bool{}
	var candidates []string
	addCand := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		candidates = append(candidates, p)
	}
	for _, q := range queued {
		addCand(q)
	}
	for _, m := range atMentionRe.FindAllStringSubmatch(rawText, -1) {
		if len(m) > 1 {
			addCand(m[1])
		}
	}

	if len(candidates) == 0 {
		return rawText, nil, nil
	}

	var textBlocks []string
	var imageParts []map[string]any
	var attachedNotes []string
	var warnings []string

	for _, rawPath := range candidates {
		abs := agent.PathWithinRoots(roots, rawPath)
		if abs == "" {
			if len(queued) > 0 && containsStr(queued, rawPath) {
				warnings = append(warnings, "拒绝附加工作区之外的文件: "+rawPath)
			}
			continue
		}
		if blocked, reason := agent.IsSensitivePath(abs); blocked {
			warnings = append(warnings, rawPath+": "+reason)
			continue
		}
		st, err := os.Stat(abs)
		if err != nil || st.IsDir() {
			if containsStr(queued, rawPath) {
				warnings = append(warnings, "找不到附件文件: "+rawPath)
			}
			continue
		}

		ext := strings.ToLower(filepath.Ext(abs))
		if mime, isImg := imageMimeByExt[ext]; isImg {
			if !supportsImages {
				warnings = append(warnings, "当前模型不支持图片输入，已跳过: "+rawPath)
				continue
			}
			if st.Size() > maxImageAttachBytes {
				warnings = append(warnings, fmt.Sprintf("图片超过 4MB 上限，已跳过: %s", rawPath))
				continue
			}
			data, err := os.ReadFile(abs)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("读取图片失败 %s: %v", rawPath, err))
				continue
			}
			b64 := base64.StdEncoding.EncodeToString(data)
			imageParts = append(imageParts, map[string]any{
				"type": "image_url",
				"image_url": map[string]any{
					"url": fmt.Sprintf("data:%s;base64,%s", mime, b64),
				},
			})
			attachedNotes = append(attachedNotes, rawPath+" (image)")
			continue
		}

		data, err := os.ReadFile(abs)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("读取附件失败 %s: %v", rawPath, err))
			continue
		}
		if isLikelyBinary(data) {
			warnings = append(warnings, "跳过二进制附件: "+rawPath)
			continue
		}
		truncated := false
		if len(data) > maxTextAttachBytes {
			data = data[:maxTextAttachBytes]
			truncated = true
		}
		content := agent.DecodeConsoleText(data)
		if truncated {
			content += "\n[truncated at 32KB]"
		}
		textBlocks = append(textBlocks, fmt.Sprintf("<attached_file path=%q>\n%s\n</attached_file>", rawPath, content))
		attachedNotes = append(attachedNotes, rawPath)
	}

	fullText := rawText
	if len(textBlocks) > 0 {
		fullText = rawText + "\n\n" + strings.Join(textBlocks, "\n\n")
	}
	if len(imageParts) == 0 {
		return fullText, attachedNotes, warnings
	}
	parts := []any{
		map[string]any{"type": "text", "text": fullText},
	}
	for _, img := range imageParts {
		parts = append(parts, img)
	}
	return parts, attachedNotes, warnings
}

func containsStr(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}
