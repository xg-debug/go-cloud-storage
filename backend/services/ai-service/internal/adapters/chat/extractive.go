package chat

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"unicode/utf8"

	ports "go-cloud-storage/backend/services/ai-service/internal/ports"
)

// Extractive is a dependency-free development fallback generator that returns
// structured JSON from the leading sentences of the document context.
type Extractive struct{}

func (Extractive) Generate(ctx context.Context, request ports.GenerationRequest) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	body := extractDocumentTag(request.Prompt)
	lines := collectMeaningfulLines(body)
	if len(lines) == 0 {
		return "", errors.New("no document text available for summary")
	}
	overview := truncateRunes(lines[0], 140)
	points := make([]string, 0, 4)
	for _, line := range lines {
		if len(points) >= 4 {
			break
		}
		trimmed := truncateRunes(line, 120)
		if trimmed != "" {
			points = append(points, trimmed)
		}
	}
	payload, err := json.Marshal(map[string]any{
		"summary":       overview,
		"points":        points,
		"tags":          extractDeterministicTags(lines),
		"suggestedName": suggestDeterministicName(request.Prompt, lines[0]),
	})
	if err != nil {
		return "", err
	}
	return string(payload), nil
}

func extractDeterministicTags(lines []string) []string {
	tags := make([]string, 0, 3)
	seen := make(map[string]struct{}, 3)
	for _, line := range lines {
		cleaned := strings.TrimSpace(strings.TrimLeft(line, "#*->• "))
		if cleaned == "" {
			continue
		}
		tag := truncateTag(cleaned, 10)
		key := strings.ToLower(tag)
		if tag == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		tags = append(tags, tag)
		if len(tags) >= 3 {
			break
		}
	}
	if len(tags) < 2 {
		for _, fallback := range []string{"文档摘要", "资料整理"} {
			if _, ok := seen[fallback]; !ok {
				tags = append(tags, fallback)
			}
			if len(tags) >= 2 {
				break
			}
		}
	}
	return tags
}

func suggestDeterministicName(prompt, firstLine string) string {
	ext := ""
	if idx := strings.Index(prompt, "文件名："); idx >= 0 {
		rest := prompt[idx+len("文件名："):]
		if newline := strings.IndexByte(rest, '\n'); newline >= 0 {
			rest = rest[:newline]
		}
		ext = strings.ToLower(strings.TrimPrefix(filepath.Ext(strings.TrimSpace(rest)), "."))
	}
	stem := strings.TrimSpace(strings.TrimLeft(firstLine, "#*->• "))
	stem = strings.Map(func(r rune) rune {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|', '\r', '\n', '\t':
			return ' '
		default:
			return r
		}
	}, stem)
	stem = strings.Join(strings.Fields(stem), " ")
	if utf8.RuneCountInString(stem) > 20 {
		stem = strings.TrimSpace(string([]rune(stem)[:20]))
	}
	if stem == "" {
		stem = "整理文档"
	}
	if ext != "" {
		return stem + "." + ext
	}
	return stem
}

func truncateTag(value string, maxRunes int) string {
	for _, sep := range []string{"：", ":", "，", ",", "。", "、", " "} {
		if idx := strings.Index(value, sep); idx > 0 {
			value = strings.TrimSpace(value[:idx])
			break
		}
	}
	if utf8.RuneCountInString(value) <= maxRunes {
		return value
	}
	return strings.TrimSpace(string([]rune(value)[:maxRunes]))
}

func extractDocumentTag(prompt string) string {
	start := strings.Index(prompt, "<document>")
	end := strings.LastIndex(prompt, "</document>")
	if start >= 0 && end > start+len("<document>") {
		return prompt[start+len("<document>") : end]
	}
	return prompt
}

func collectMeaningfulLines(text string) []string {
	var out []string
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || (strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]")) || line == "...（中间内容略）..." {
			continue
		}
		out = append(out, line)
	}
	return out
}

func truncateRunes(value string, maxRunes int) string {
	if utf8.RuneCountInString(value) <= maxRunes {
		return value
	}
	runes := []rune(value)
	return strings.TrimSpace(string(runes[:maxRunes])) + "…"
}

var _ ports.TextGenerator = Extractive{}
