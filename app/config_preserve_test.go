package app

import (
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
)

const oldConfigWithNameKeep = `cron-expression: '15 * * * *'
name-keep-regex:
  - '(?i)\d+(?:\.\d+)?x'
max-latency: 1500
`

// 模拟 WebUI 旧快照保存：新内容缺少 name-keep-regex，应被补回。
func TestPreserveCustomConfigKeysRestoresMissingField(t *testing.T) {
	newContent := "cron-expression: '15 * * * *'\nmax-latency: 0\n"

	out, restored := preserveCustomConfigKeys(oldConfigWithNameKeep, newContent)

	if len(restored) != 1 || restored[0] != "name-keep-regex" {
		t.Fatalf("restored = %v, want [name-keep-regex]", restored)
	}

	var cfg map[string]any
	if err := yaml.Unmarshal([]byte(out), &cfg); err != nil {
		t.Fatalf("补回后的 YAML 无法解析: %v\n%s", err, out)
	}
	tags, ok := cfg["name-keep-regex"].([]any)
	if !ok || len(tags) != 1 || tags[0] != `(?i)\d+(?:\.\d+)?x` {
		t.Fatalf("name-keep-regex = %#v, want [\"(?i)\\\\d+(?:\\\\.\\\\d+)?x\"]", cfg["name-keep-regex"])
	}
	// 其它字段不能被破坏。
	if cfg["max-latency"] == nil {
		t.Fatalf("max-latency 丢失: %s", out)
	}
}

// 新内容显式写成空列表，说明用户主动清空，不应补回。
func TestPreserveCustomConfigKeysRespectsExplicitEmpty(t *testing.T) {
	newContent := "cron-expression: '15 * * * *'\nname-keep-regex: []\nmax-latency: 0\n"

	out, restored := preserveCustomConfigKeys(oldConfigWithNameKeep, newContent)

	if len(restored) != 0 {
		t.Fatalf("restored = %v, want empty", restored)
	}
	if out != newContent {
		t.Fatalf("内容被意外修改:\n%s", out)
	}
}

// 旧配置本身为空时不做任何事。
func TestPreserveCustomConfigKeysNoOldValue(t *testing.T) {
	out, restored := preserveCustomConfigKeys("cron-expression: '15 * * * *'\n", "cron-expression: '15 * * * *'\nmax-latency: 0\n")
	if len(restored) != 0 || !strings.Contains(out, "max-latency: 0") {
		t.Fatalf("restored = %v, out = %q", restored, out)
	}
}

// 普通字段（非白名单）不参与回填，避免妨碍用户通过 YAML 编辑器删改。
func TestPreserveCustomConfigKeysIgnoresOtherFields(t *testing.T) {
	old := "cron-expression: '15 * * * *'\nsuccess-limit: 200\n"
	newContent := "cron-expression: '15 * * * *'\n"
	out, restored := preserveCustomConfigKeys(old, newContent)
	if len(restored) != 0 {
		t.Fatalf("restored = %v, want empty", restored)
	}
	if strings.Contains(out, "success-limit") {
		t.Fatalf("不应回填非白名单字段:\n%s", out)
	}
}
