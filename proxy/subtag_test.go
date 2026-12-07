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
