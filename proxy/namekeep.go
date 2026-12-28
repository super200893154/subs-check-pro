package proxies

import (
	"log/slog"
	"regexp"
	"strings"
	"sync/atomic"

	"github.com/sinspired/subs-check-pro/v3/config"
)

// MaxKeepTags 限制单个节点最多保留几条提取到的原始标注，
// 防止用户配置过宽的正则（例如 '.'）把节点名撑爆。
const MaxKeepTags = 8

// keepTagPatterns 保存当前生效的“保留原始标注”正则集合。
// 由 RefreshNameKeepRegex 在每轮检测开始时刷入，读取端无锁并发安全。
var keepTagPatterns atomic.Pointer[[]*regexp.Regexp]

// keepTagDecor 用于判断某个标签段是否“只剩下装饰符”（可整体丢弃）。
// 包含机场常见的分隔符与括号：删除标注后残留的「 · 」之类不会留在名字里。
const keepTagDecor = " \t·・-–—_:：,，;；/|()（）[]【】\"'“”"

// keepTagEdge 用于清理标签段被删除标注后残留在两端的装饰符。
// 刻意不含括号与 '|'：像 [原生|机房] 这类 ISP 标签必须原样保留。
const keepTagEdge = " \t·・-–—_:：,，;；/"

// RefreshNameKeepRegex 根据当前配置重建“保留原始标注”的正则集合。
// 每轮检测开始时调用一次即可；配置热重载后下一轮检测自动生效。
func RefreshNameKeepRegex() {
	raw := config.GlobalConfig.NameKeepRegex
	if len(raw) == 0 {
		keepTagPatterns.Store(nil)
		return
	}

	compiled := make([]*regexp.Regexp, 0, len(raw))
	for _, expr := range raw {
		expr = strings.TrimSpace(expr)
		if expr == "" {
			continue
		}
		re, err := regexp.Compile(expr)
		if err != nil {
			slog.Warn("name-keep-regex 正则无效，已跳过", "regex", expr, "error", err)
			continue
		}
		compiled = append(compiled, re)
	}

	if len(compiled) == 0 {
		keepTagPatterns.Store(nil)
		return
	}
	keepTagPatterns.Store(&compiled)
}

// NameKeepEnabled 报告本轮是否配置了“保留原始标注”规则。
func NameKeepEnabled() bool {
	pats := keepTagPatterns.Load()
	return pats != nil && len(*pats) > 0
}

// ExtractKeepTags 从原始节点名中提取需要保留的标注。
//
// 例：🇰🇷 韩国01｜首尔直连 · 0.5x → ["0.5x"]
//
// 多个正则的命中结果按出现顺序去重合并；结果两端只保留标注本身，
// 机场用来分隔的中点和空格会被去掉，方便客户端按关键字匹配。
func ExtractKeepTags(name string) []string {
	pats := keepTagPatterns.Load()
	if pats == nil || len(*pats) == 0 || name == "" {
		return nil
	}

	var out []string
	seen := make(map[string]struct{}, 4)
	for _, re := range *pats {
		for _, hit := range re.FindAllString(name, MaxKeepTags) {
			tag := strings.Trim(hit, keepTagDecor)
			if tag == "" {
				continue
			}
			if _, dup := seen[tag]; dup {
				continue
			}
			seen[tag] = struct{}{}
			out = append(out, tag)
			if len(out) >= MaxKeepTags {
				return out
			}
		}
	}
	return out
}

// IsKeepTagSegment 报告节点名中的某一段是否就是某一提取正则的完整命中。
// 用于 stripTrailingGeneratedTags：由本工具追加的标注会在下一轮被剥掉后重新追加，
// 避免出现 "…|2x|2x" 这样的重复。
func IsKeepTagSegment(seg string) bool {
	pats := keepTagPatterns.Load()
	if pats == nil || len(*pats) == 0 {
		return false
	}

	seg = strings.TrimSpace(seg)
	if seg == "" {
		return false
	}
	for _, re := range *pats {
		if hit := re.FindString(seg); hit != "" && strings.TrimSpace(hit) == seg {
			return true
		}
	}
	return false
}

// reKeepSpaceRun 把删除标注后留下的连续空格压成单个，避免名字里出现「HK  Plus」。
var reKeepSpaceRun = regexp.MustCompile(`[ \t]{2,}`)

// StripKeepTags 从名称中删除所有已命中的标注文本，并清理因此产生的空标签段。
//
// 典型用法：重命名后再统一追加本轮提取到的标注，保证同一标注在名字里
// 只出现一次，且位置固定在末尾，便于客户端做正则分流。
func StripKeepTags(name string) string {
	pats := keepTagPatterns.Load()
	if pats == nil || len(*pats) == 0 || name == "" {
		return name
	}

	stripped := name
	for _, re := range *pats {
		stripped = re.ReplaceAllString(stripped, "")
	}
	if stripped == name {
		return name
	}

	// 删除后可能留下「 · 」这类装饰符和空标签段，逐段清理；
	// 闭合的 [...] 段（如 ISP 标签）保持原样。
	segs := SplitNameSegments(stripped)
	kept := make([]string, 0, len(segs))
	for _, seg := range segs {
		if strings.Trim(seg, keepTagDecor) == "" {
			continue
		}
		clean := strings.Trim(strings.Trim(seg, keepTagEdge), " \t")
		clean = strings.TrimSpace(reKeepSpaceRun.ReplaceAllString(clean, " "))
		if clean == "" {
			continue
		}
		kept = append(kept, clean)
	}
	return strings.Join(kept, "|")
}

// SplitNameSegments 按 '|' 分段，但保持闭合的 [...]（例如 [广播|机房]）不被拆开。
func SplitNameSegments(s string) []string {
	var parts []string
	start := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '[':
			if closeIdx := strings.IndexByte(s[i+1:], ']'); closeIdx >= 0 {
				i += closeIdx + 1
			}
		case '|':
			parts = append(parts, s[start:i])
			start = i + 1
		}
	}
	parts = append(parts, s[start:])
	return parts
}
