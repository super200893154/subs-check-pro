package proxies

import (
	"testing"

	"github.com/sinspired/subs-check-pro/v3/config"
)

// withSkipMarkers 临时设置配置里的跳过测速标记，返回恢复函数。
func withSkipMarkers(t *testing.T, tags ...string) func() {
	t.Helper()
	old := config.GlobalConfig.SpeedTestSkipTags
	config.GlobalConfig.SpeedTestSkipTags = tags
	RefreshSkipSpeedMarkers()
	return func() {
		config.GlobalConfig.SpeedTestSkipTags = old
		RefreshSkipSpeedMarkers()
	}
}

func TestSplitSubTag(t *testing.T) {
	cases := []struct {
		tag  string
		want []string
	}{
		{"", nil},
		{"   ", nil},
		{"iKuuu", []string{"iKuuu"}},
		{"iKuuu#nospeed", []string{"iKuuu", "nospeed"}},
		{"#nospeed", []string{"nospeed"}},
		{"iKuuu##nospeed#", []string{"iKuuu", "nospeed"}},
	}

	for _, c := range cases {
		got := SplitSubTag(c.tag)
		if len(got) != len(c.want) {
			t.Fatalf("SplitSubTag(%q) = %v, want %v", c.tag, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("SplitSubTag(%q) = %v, want %v", c.tag, got, c.want)
			}
		}
	}
}

func TestSkipSpeedSubTagAndClean(t *testing.T) {
	restore := withSkipMarkers(t, "nospeed", "#NoSpeed2")
	defer restore()

	cases := []struct {
		tag      string
		wantSkip bool
		wantName string
	}{
		{"iKuuu", false, "iKuuu"},
		{"iKuuu#nospeed", true, "iKuuu"},
		{"iKuuu#NOSPEED", true, "iKuuu"},
		{"nospeed2#iKuuu", true, "iKuuu"},
		{"nospeed", true, ""},
		{"秀云#nospeed#备注", true, "秀云#备注"},
	}

	for _, c := range cases {
		if got := SkipSpeedSubTag(c.tag); got != c.wantSkip {
			t.Fatalf("SkipSpeedSubTag(%q) = %v, want %v", c.tag, got, c.wantSkip)
		}
		if got := CleanSubTag(c.tag); got != c.wantName {
			t.Fatalf("CleanSubTag(%q) = %q, want %q", c.tag, got, c.wantName)
		}
	}
}

func TestSkipSpeedDisabledKeepsTagLiteral(t *testing.T) {
	restore := withSkipMarkers(t)
	defer restore()

	// 未配置标记时，带 # 的 tag 原样保留（兼容"昵称里本来就带 #"的旧用法）
	if got := CleanSubTag("iKuuu#nospeed"); got != "iKuuu#nospeed" {
		t.Fatalf("CleanSubTag 未配置标记时 = %q, want 原样", got)
	}
	if SkipSpeedSubTag("iKuuu#nospeed") {
		t.Fatal("未配置标记时不应命中跳过测速")
	}
}

func TestDisplayTagFromURL(t *testing.T) {
	restore := withSkipMarkers(t, "nospeed")
	defer restore()

	cases := []struct {
		url  string
		want string
	}{
		{"https://sub.litehengrui.top/s/token#HXY#nospeed", "HXY"},
		{"https://sub-1-ry.top/token/v1.xxx#秀云", "秀云"},
		{"https://example.com/sub?token=x#秀云#nospeed#备注", "秀云#备注"},
		{"https://example.com/sub#%E7%A7%80%E4%BA%91#nospeed", "秀云"},
		{"https://example.com/sub", ""},
		{"https://example.com/sub#nospeed", ""},
		{"http://127.0.0.1:8199/all.yaml#LastResult", "LastResult"},
	}
	for _, c := range cases {
		if got := DisplayTagFromURL(c.url); got != c.want {
			t.Fatalf("DisplayTagFromURL(%q) = %q, want %q", c.url, got, c.want)
		}
	}
}

func TestMergeSkipSpeedFlag(t *testing.T) {
	marked := map[string]any{SkipSpeedKey: true}
	plain := map[string]any{"name": "n"}

	mergeSkipSpeedFlag(plain, marked)
	if !IsSkipSpeed(plain) {
		t.Fatal("合并后普通副本应带上跳过测速标记")
	}

	// 反向不传播：已标记的不会被普通副本清除
	mergeSkipSpeedFlag(marked, map[string]any{"name": "n2"})
	if !IsSkipSpeed(marked) {
		t.Fatal("已标记的节点不应被普通副本覆盖掉标记")
	}
}

// identifyLocalSubType 必须返回原始 fragment，否则控制段在判定前就被丢掉，
// 订阅永远不会命中跳过测速（2026-12-07 实测踩过）。
func TestIdentifyLocalSubTypeKeepsControlSegment(t *testing.T) {
	restore := withSkipMarkers(t, "nospeed")
	defer restore()

	_, _, tag := identifyLocalSubType(
		"http://192.168.2.1:8299/U0czKI0gc2hEG5pQlATQ/download/collection/iKuuu#iKuuu#nospeed",
		"8199", "8299")

	if tag != "iKuuu#nospeed" {
		t.Fatalf("identifyLocalSubType tag = %q, want 原始 fragment", tag)
	}
	if !SkipSpeedSubTag(tag) {
		t.Fatal("原始 fragment 应命中跳过测速标记")
	}
	if got := CleanSubTag(tag); got != "iKuuu" {
		t.Fatalf("CleanSubTag = %q, want iKuuu", got)
	}
}

// LastResult 只是本地结果占位，不能把真实订阅来源顶掉。
func TestInheritSubTag(t *testing.T) {
	// 占位来源 → 用真实来源补回
	dst := map[string]any{"sub_tag": "LastResult"}
	inheritSubTag(dst, map[string]any{"sub_tag": "iKuuu"})
	if dst["sub_tag"] != "iKuuu" {
		t.Fatalf("sub_tag = %v, want iKuuu", dst["sub_tag"])
	}

	// 已有真实来源 → 不被别的来源覆盖
	dst = map[string]any{"sub_tag": "秀云"}
	inheritSubTag(dst, map[string]any{"sub_tag": "iKuuu"})
	if dst["sub_tag"] != "秀云" {
		t.Fatalf("sub_tag = %v, want 秀云", dst["sub_tag"])
	}

	// 空来源 → 用真实来源补回
	dst = map[string]any{}
	inheritSubTag(dst, map[string]any{"sub_tag": "ERMAOZI"})
	if dst["sub_tag"] != "ERMAOZI" {
		t.Fatalf("sub_tag = %v, want ERMAOZI", dst["sub_tag"])
	}

	// 双方都是占位 → 保持原样（无法回溯，交给下一轮）
	dst = map[string]any{"sub_tag": "LastResult"}
	inheritSubTag(dst, map[string]any{"sub_tag": "History"})
	if dst["sub_tag"] != "LastResult" {
		t.Fatalf("sub_tag = %v, want LastResult", dst["sub_tag"])
	}
}

func TestMergeNodeMeta(t *testing.T) {
	// 高优先级 LastResult 副本 + 低优先级带标记的真实订阅副本
	last := map[string]any{"sub_tag": "LastResult"}
	real := map[string]any{"sub_tag": "iKuuu", SkipSpeedKey: true}

	mergeNodeMeta(last, real)
	if last["sub_tag"] != "iKuuu" {
		t.Fatalf("sub_tag = %v, want 真实来源", last["sub_tag"])
	}
	if !IsSkipSpeed(last) {
		t.Fatal("跳过测速标记应随真实副本一起补回")
	}
}
