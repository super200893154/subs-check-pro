package app

import (
	"strings"

	"github.com/goccy/go-yaml"
)

// customConfigKeys 是本 fork 新增、但上游 WebUI（subs-check-pro-webui）表单
// 不认识的顶层配置键。
//
// WebUI 的「表单模式」保存流程是：用页面加载时缓存的旧 YAML 快照
// （YAML.parseDocument(_rawConfigYaml)）逐个 doc.set 表单字段，再把整份文档
// 回传后端覆盖写入。若页面快照加载于这些键写入之前，快照里根本没有它们，
// 整份回写就会把它们静默抹掉（2026-12-28 name-keep-regex 就是这样丢的）。
//
// 这里在写入前做一次白名单保全：旧文件里有、而新内容里完全缺失的自定义键，
// 用旧值补回。显式写成空列表/空值（新内容里存在该键）视为用户主动清空，不补。
var customConfigKeys = []string{
	"name-keep-regex",
	"ipv6-check",
	"ipv6-check-timeout",
	"ipv6-check-targets",
	"speed-test-skip-tags",
}

// preserveCustomConfigKeys 在写入新配置前，把旧文件中存在但新内容缺失的
// 自定义字段补回。返回最终要写入的内容，以及被补回的字段名。
func preserveCustomConfigKeys(oldContent, newContent string) (string, []string) {
	if strings.TrimSpace(oldContent) == "" || strings.TrimSpace(newContent) == "" {
		return newContent, nil
	}

	var oldCfg, newCfg map[string]any
	if err := yaml.Unmarshal([]byte(oldContent), &oldCfg); err != nil {
		return newContent, nil
	}
	if err := yaml.Unmarshal([]byte(newContent), &newCfg); err != nil {
		return newContent, nil
	}

	var restored []string
	var appended strings.Builder
	for _, key := range customConfigKeys {
		oldVal, ok := oldCfg[key]
		if !ok || isEmptyConfigValue(oldVal) {
			continue
		}
		if _, exists := newCfg[key]; exists {
			// 新内容显式包含该键（即使是空列表），尊重用户操作。
			continue
		}
		block, err := yaml.Marshal(map[string]any{key: oldVal})
		if err != nil {
			continue
		}
		appended.WriteString("\n")
		appended.WriteString(strings.TrimRight(string(block), "\n"))
		appended.WriteString("\n")
		restored = append(restored, key)
	}

	if len(restored) == 0 {
		return newContent, nil
	}

	out := newContent
	if !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	out += appended.String()
	return out, restored
}

// isEmptyConfigValue 判断配置值是否为空，用于跳过无意义的回填。
func isEmptyConfigValue(v any) bool {
	switch t := v.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(t) == ""
	case []any:
		return len(t) == 0
	case []string:
		return len(t) == 0
	case map[string]any:
		return len(t) == 0
	}
	return false
}
