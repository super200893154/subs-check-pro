package proxies

import (
	"net/url"
	"strings"
	"sync/atomic"

	"github.com/sinspired/subs-check-pro/v3/config"
)

// SubTagSep 订阅地址 #tag 中串联多个标记的分隔符。
//
// 订阅地址的 fragment 本身就是一个标签（如 #iKuuu），约定可以用 '#' 再追加
// 控制段，例如 http://host:8299/xxx/iKuuu#iKuuu#nospeed：
//   - 第一段 iKuuu 是展示用来源标记，照旧写进节点名；
//   - 其余段（nospeed）只在检测流水线里当开关用，不写进节点名。
const SubTagSep = "#"

// SkipSpeedKey 是节点 map 上的检测期标记：true 表示该节点只测延迟，不参与测速下载。
//
// 它只在内存里流转：写入方是解析订阅时的 #tag 判定，读取方是测活阶段的流水线分流，
// 输出前由 check.CleanupMetadata 统一删除，不落进 all.yaml / mihomo.yaml / Sub-Store。
// 开启 use-last-result 时，同一物理节点每轮仍会从原订阅重新解析一次，
// 去重合并会把标记取并集（见 mergeSkipSpeedFlag），因此标记能跨轮次稳定生效。
const SkipSpeedKey = "x-skip-speed-test"

// skipSpeedMarkers 保存当前生效的“跳过测速”标记集合，元素已转小写。
// 由 RefreshSkipSpeedMarkers 在每轮检测开始时刷入，读取端无锁并发安全。
var skipSpeedMarkers atomic.Pointer[map[string]struct{}]

// RefreshSkipSpeedMarkers 根据当前配置重建“跳过测速”标记集合。
// 每轮检测开始时调用一次即可；配置热重载后下一轮检测自动生效。
func RefreshSkipSpeedMarkers() {
	tags := config.GlobalConfig.SpeedTestSkipTags
	if len(tags) == 0 {
		skipSpeedMarkers.Store(nil)
		return
	}

	m := make(map[string]struct{}, len(tags))
	for _, raw := range tags {
		// 允许写成 "#nospeed" 或 "nospeed"，两处都容忍前导分隔符
		seg := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), SubTagSep)))
		if seg == "" {
			continue
		}
		m[seg] = struct{}{}
	}

	if len(m) == 0 {
		skipSpeedMarkers.Store(nil)
		return
	}
	skipSpeedMarkers.Store(&m)
}

// SkipSpeedTagEnabled 报告本轮是否配置了“跳过测速”标记。
func SkipSpeedTagEnabled() bool {
	return skipSpeedMarkers.Load() != nil
}

// SplitSubTag 按 '#' 拆分订阅 #tag，丢弃空段与首尾空格。
// 例：iKuuu#nospeed → ["iKuuu", "nospeed"]
func SplitSubTag(tag string) []string {
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return nil
	}

	parts := strings.Split(tag, SubTagSep)
	out := parts[:0]
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// SkipSpeedSubTag 判断该订阅 #tag 是否带“跳过测速”标记，命中即不参与测速。
func SkipSpeedSubTag(tag string) bool {
	markers := skipSpeedMarkers.Load()
	if markers == nil || *markers == nil {
		return false
	}
	for _, seg := range SplitSubTag(tag) {
		if _, ok := (*markers)[strings.ToLower(seg)]; ok {
			return true
		}
	}
	return false
}

// CleanSubTag 返回用于节点命名的 #tag：剔除全部控制段，只保留展示段。
// 例：iKuuu#nospeed → iKuuu；nospeed → ""
func CleanSubTag(tag string) string {
	markers := skipSpeedMarkers.Load()
	if markers == nil || *markers == nil {
		return strings.TrimSpace(tag)
	}

	segs := SplitSubTag(tag)
	kept := segs[:0]
	for _, seg := range segs {
		if _, ok := (*markers)[strings.ToLower(seg)]; ok {
			continue
		}
		kept = append(kept, seg)
	}
	return strings.Join(kept, SubTagSep)
}

// DisplayTagFromURL 返回订阅 URL 的展示用来源标签：
// 解析 URL fragment，并按当前 speed-test-skip-tags 剔除控制段。
// 无 fragment（或全部为控制段）时返回空字符串；LastResult/History
// 等本地续存源占位标签会原样返回，由调用方按场景排除。
func DisplayTagFromURL(rawURL string) string {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return ""
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return CleanSubTag(u.Fragment)
}

// IsSkipSpeed 判断节点是否被标记为“只测延迟、不测速”。
func IsSkipSpeed(proxy map[string]any) bool {
	v, _ := proxy[SkipSpeedKey].(bool)
	return v
}

// mergeSkipSpeedFlag 去重合并时把 dst 与 src 的“跳过测速”判定取并集：
// 同一物理节点在任一打过标记的订阅里出现过，就按跳过测速处理。
func mergeSkipSpeedFlag(dst, src map[string]any) {
	if dst == nil || src == nil {
		return
	}
	if !IsSkipSpeed(src) {
		return
	}
	if IsSkipSpeed(dst) {
		return
	}
	dst[SkipSpeedKey] = true
}

// isRealSubTag 报告某个 sub_tag 是否携带真实订阅来源；
// LastResult/History 只是本地结果标记，空值同样视为无效。
func isRealSubTag(v any) bool {
	s, _ := v.(string)
	switch strings.TrimSpace(s) {
	case "", "LastResult", "History":
		return false
	}
	return true
}

// inheritSubTag 去重合并时补回真实订阅来源：
// dst 的来源只是 LastResult/History 或为空时，用 src 的真实来源覆盖。
func inheritSubTag(dst, src map[string]any) {
	if dst == nil || src == nil {
		return
	}
	if isRealSubTag(dst["sub_tag"]) {
		return
	}
	if isRealSubTag(src["sub_tag"]) {
		dst["sub_tag"] = src["sub_tag"]
	}
}

// mergeNodeMeta 合并同一物理节点的两份副本：跳过测速判定取并集，
// 真实订阅来源优先保留（LastResult 这类占位来源会被原订阅覆盖）。
func mergeNodeMeta(dst, src map[string]any) {
	if dst == nil || src == nil {
		return
	}
	mergeSkipSpeedFlag(dst, src)
	inheritSubTag(dst, src)
	mergeKeepTags(dst, src)
}
