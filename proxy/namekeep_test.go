package proxies

import (
	"reflect"
	"testing"

	"github.com/sinspired/subs-check-pro/v3/config"
)

// withNameKeepRegex 临时设置 name-keep-regex，返回恢复函数。
func withNameKeepRegex(t *testing.T, exprs ...string) func() {
	t.Helper()
	old := config.GlobalConfig.NameKeepRegex
	config.GlobalConfig.NameKeepRegex = exprs
	RefreshNameKeepRegex()
	return func() {
		config.GlobalConfig.NameKeepRegex = old
		RefreshNameKeepRegex()
	}
}

func TestNameKeepDisabledKeepsNameLiteral(t *testing.T) {
	restore := withNameKeepRegex(t)
	defer restore()

	if NameKeepEnabled() {
		t.Fatal("未配置 name-keep-regex 时不应启用")
	}

	name := "🇺🇸 美国01｜CN2电信 · 2x"
	if tags := ExtractKeepTags(name); tags != nil {
		t.Fatalf("未启用时 ExtractKeepTags = %v, want nil", tags)
	}
	if got := StripKeepTags(name); got != name {
		t.Fatalf("未启用时 StripKeepTags = %q, want 原样 %q", got, name)
	}
	if IsKeepTagSegment("2x") {
		t.Fatal("未启用时不应把任何段当作保留标注")
	}
}

func TestNameKeepInvalidRegexIgnored(t *testing.T) {
	restore := withNameKeepRegex(t, "(", `(?i)\d+(?:\.\d+)?x`)
	defer restore()

	if !NameKeepEnabled() {
		t.Fatal("应至少保留一条可用正则")
	}
	if tags := ExtractKeepTags("Node · 2x"); !reflect.DeepEqual(tags, []string{"2x"}) {
		t.Fatalf("非法正则不应影响可用正则: %v", tags)
	}
}

func TestExtractKeepTags(t *testing.T) {
	restore := withNameKeepRegex(t, `(?i)\d+(?:\.\d+)?x`)
	defer restore()

	cases := []struct {
		name string
		want []string
	}{
		{"🇺🇸 美国01｜CN2电信 · 2x", []string{"2x"}},
		{"🇰🇷 韩国01｜首尔直连 · 0.5x", []string{"0.5x"}},
		{"🇭🇰 香港01｜三网直连", nil},
		{"🇸🇬 新加坡01｜直连高速 · 2X", []string{"2X"}},
		{"Node 2x · 2x", []string{"2x"}},
		{"US2x_1|7.3MB/s|0%|[原生|机房]", []string{"2x"}},
		{"", nil},
	}

	for _, c := range cases {
		got := ExtractKeepTags(c.name)
		if !reflect.DeepEqual(got, c.want) {
			t.Fatalf("ExtractKeepTags(%q) = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestExtractKeepTagsMultipleRegex(t *testing.T) {
	restore := withNameKeepRegex(t, `(?i)\d+(?:\.\d+)?x`, `(?i)x\d+(?:\.\d+)?`, `(?i)\d+(?:\.\d+)?倍`)
	defer restore()

	got := ExtractKeepTags("HK · 2x · x3 · 5倍 · 2x")
	want := []string{"2x", "x3", "5倍"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ExtractKeepTags = %v, want %v", got, want)
	}
}

func TestIsKeepTagSegment(t *testing.T) {
	restore := withNameKeepRegex(t, `(?i)\d+(?:\.\d+)?x`)
	defer restore()

	yes := []string{"2x", "0.5x", "2X", " 2x "}
	for _, seg := range yes {
		if !IsKeepTagSegment(seg) {
			t.Fatalf("IsKeepTagSegment(%q) = false, want true", seg)
		}
	}

	no := []string{"", "节点2x", "[原生|机房]", "7.3MB/s", "0%", "V6✓", "· 2x"}
	for _, seg := range no {
		if IsKeepTagSegment(seg) {
			t.Fatalf("IsKeepTagSegment(%q) = true, want false", seg)
		}
	}
}

func TestStripKeepTags(t *testing.T) {
	restore := withNameKeepRegex(t, `(?i)\d+(?:\.\d+)?x`)
	defer restore()

	cases := []struct {
		in   string
		want string
	}{
		{
			"🇺🇸US²_1|7.3MB/s|0%|GM|YT|HXY|[原生|机房]|2x",
			"🇺🇸US²_1|7.3MB/s|0%|GM|YT|HXY|[原生|机房]",
		},
		{
			"🇰🇷KR²_1|3.5MB/s|0%|GM|YT|HXY|[原生|商宽]|0.5x",
			"🇰🇷KR²_1|3.5MB/s|0%|GM|YT|HXY|[原生|商宽]",
		},
		{"🇺🇸 美国01｜CN2电信 · 2x", "🇺🇸 美国01｜CN2电信"},
		{"🇰🇷 韩国01｜首尔直连 · 0.5x", "🇰🇷 韩国01｜首尔直连"},
		{"HK 2x Plus|A", "HK Plus|A"},
		{"🇭🇰 香港01｜三网直连", "🇭🇰 香港01｜三网直连"},
		{"", ""},
	}

	for _, c := range cases {
		if got := StripKeepTags(c.in); got != c.want {
			t.Fatalf("StripKeepTags(%q) = %q, want %q", c.in, got, c.want)
		}
		if got := StripKeepTags(c.want); got != c.want {
			t.Fatalf("StripKeepTags 应幂等：StripKeepTags(%q) = %q", c.want, got)
		}
	}
}

func TestSplitNameSegmentsKeepsBracketTag(t *testing.T) {
	got := SplitNameSegments("HK_1|7.3MB/s|[原生|机房]|2x")
	want := []string{"HK_1", "7.3MB/s", "[原生|机房]", "2x"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("SplitNameSegments = %v, want %v", got, want)
	}
}

func TestNodeKeepTagsFieldSurvivesStaleName(t *testing.T) {
	restore := withNameKeepRegex(t, `(?i)\d+(?:\.\d+)?x`)
	defer restore()

	// 模拟 use-last-result：名字是上一轮重命名后的结果（已无标注），
	// 标注只记录在节点字段里（all.yaml 读回时是 []any）。
	proxy := map[string]any{
		"name":      "🇺🇸US²_1|850ms|0%|GM|YT|HXY|[原生|机房]",
		KeepTagsKey: []any{"2x"},
	}
	if got := NodeKeepTags(proxy); !reflect.DeepEqual(got, []string{"2x"}) {
		t.Fatalf("NodeKeepTags = %v, want [2x]", got)
	}
	if v, ok := proxy[KeepTagsKey].([]string); !ok || len(v) != 1 || v[0] != "2x" {
		t.Fatalf("字段应规范化为 []string: %#v", proxy[KeepTagsKey])
	}

	// 名字里也有标注时取并集、去重。
	proxy2 := map[string]any{
		"name":      "🇰🇷 韩国01｜首尔直连 · 0.5x",
		KeepTagsKey: []string{"2x", "0.5x"},
	}
	if got := NodeKeepTags(proxy2); !reflect.DeepEqual(got, []string{"2x", "0.5x"}) {
		t.Fatalf("NodeKeepTags 应取并集: %v", got)
	}
}

func TestMergeKeepTagsUnion(t *testing.T) {
	dst := map[string]any{KeepTagsKey: []string{"0.5x"}}
	src := map[string]any{KeepTagsKey: []string{"2x"}}
	mergeKeepTags(dst, src)

	want := []string{"0.5x", "2x"}
	if got, _ := dst[KeepTagsKey].([]string); !reflect.DeepEqual(got, want) {
		t.Fatalf("mergeKeepTags = %v, want %v", got, want)
	}
	// 不带标注的副本不应清掉已有标注。
	mergeKeepTags(dst, map[string]any{})
	if got, _ := dst[KeepTagsKey].([]string); !reflect.DeepEqual(got, want) {
		t.Fatalf("空副本不应清掉标注: %v", got)
	}
}

func TestSetNodeKeepTagsIgnoresEmpty(t *testing.T) {
	proxy := map[string]any{}
	SetNodeKeepTags(proxy, nil)
	SetNodeKeepTags(proxy, []string{" ", ""})
	if _, ok := proxy[KeepTagsKey]; ok {
		t.Fatal("空白标注不应写入字段")
	}
}
