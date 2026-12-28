package check

import (
	"context"
	"strings"
	"testing"

	"github.com/sinspired/subs-check-pro/v3/config"
	proxyutils "github.com/sinspired/subs-check-pro/v3/proxy"
)

// withNameKeepConfig 临时替换全局配置并刷新 proxy 包的保留标注正则。
func withNameKeepConfig(t *testing.T, cfg *config.Config) {
	t.Helper()
	old := config.GlobalConfig
	config.GlobalConfig = cfg
	proxyutils.RefreshNameKeepRegex()
	proxyutils.ResetRenameCounter()
	t.Cleanup(func() {
		config.GlobalConfig = old
		proxyutils.RefreshNameKeepRegex()
		proxyutils.ResetRenameCounter()
	})
}

// TestNameKeepTagInRename 覆盖「按国家重命名」主路径：原名里的倍率标注必须
// 保留在新名字末尾，且连续两轮检测（use-last-result 回读）不重复。
func TestNameKeepTagInRename(t *testing.T) {
	withNameKeepConfig(t, &config.Config{
		RenameNode:        true,
		MediaCheckTimeout: 1,
		NameKeepRegex:     []string{`(?i)\d+(?:\.\d+)?x`},
	})

	pc := &ProxyChecker{knownSubTags: map[string]struct{}{}}
	res := &Result{
		Proxy:          map[string]any{"name": "🇺🇸 美国01｜CN2电信 · 2x", "sub_tag": "HXY"},
		Country:        "美国",
		CountryCodeTag: "US",
	}
	pc.updateProxyName(res, &ProxyClient{}, 0, 0, false, nil, "", "", context.Background())

	name, _ := res.Proxy["name"].(string)
	if !strings.HasSuffix(name, "|2x") {
		t.Fatalf("重命名后应保留倍率标注: %q", name)
	}
	if strings.Count(name, "2x") != 1 {
		t.Fatalf("倍率标注应恰好出现一次: %q", name)
	}
	if !strings.Contains(name, "HXY") {
		t.Fatalf("既有标签不应丢失: %q", name)
	}

	// 第二轮：名字来自上一轮输出，标注已存在，不能变成 2x|2x。
	res2 := &Result{
		Proxy:          map[string]any{"name": name, "sub_tag": "HXY"},
		Country:        "美国",
		CountryCodeTag: "US",
	}
	pc.updateProxyName(res2, &ProxyClient{}, 0, 0, false, nil, "", "", context.Background())
	name2, _ := res2.Proxy["name"].(string)
	if strings.Count(name2, "2x") != 1 || !strings.HasSuffix(name2, "|2x") {
		t.Fatalf("第二轮应幂等: %q", name2)
	}
}

// TestNameKeepTagFallbackName 覆盖「新名字里保留原名主体」的兜底分支
// （IP 定位失败、Country 为空），旧标注同样只能保留一份。
func TestNameKeepTagFallbackName(t *testing.T) {
	withNameKeepConfig(t, &config.Config{
		RenameNode:        true,
		MediaCheckTimeout: 1,
		NameKeepRegex:     []string{`(?i)\d+(?:\.\d+)?x`},
	})

	pc := &ProxyChecker{knownSubTags: map[string]struct{}{}}
	res := &Result{
		Proxy: map[string]any{"name": "🇭🇰 香港01｜三网直连 · 2x", "sub_tag": "HXY"},
	}
	// 标记位置查询已尝试，跳过需要真实网络客户端的 IP 定位分支。
	res.IPDiagnostics.Attempted = true
	pc.updateProxyName(res, &ProxyClient{}, 0, 0, false, nil, "", "", context.Background())

	name, _ := res.Proxy["name"].(string)
	if !strings.HasSuffix(name, "|2x") {
		t.Fatalf("兜底命名后应保留倍率标注: %q", name)
	}
	if strings.Count(name, "2x") != 1 {
		t.Fatalf("兜底命名下倍率标注应恰好一次: %q", name)
	}

	// 再喂一轮，验证兜底分支同样幂等。
	res2 := &Result{
		Proxy: map[string]any{"name": name, "sub_tag": "HXY"},
	}
	res2.IPDiagnostics.Attempted = true
	pc.updateProxyName(res2, &ProxyClient{}, 0, 0, false, nil, "", "", context.Background())
	name2, _ := res2.Proxy["name"].(string)
	if strings.Count(name2, "2x") != 1 || !strings.HasSuffix(name2, "|2x") {
		t.Fatalf("兜底分支第二轮应幂等: %q", name2)
	}
}

// TestNameKeepTagWithoutRename 覆盖 rename-node:false：原名主体保留，
// 倍率标注统一挪到名字末尾，不重复。
func TestNameKeepTagWithoutRename(t *testing.T) {
	withNameKeepConfig(t, &config.Config{
		RenameNode:        false,
		MediaCheckTimeout: 1,
		NameKeepRegex:     []string{`(?i)\d+(?:\.\d+)?x`},
	})

	pc := &ProxyChecker{knownSubTags: map[string]struct{}{}}
	res := &Result{
		Proxy: map[string]any{"name": "🇺🇸 美国01｜CN2电信 · 2x", "sub_tag": "HXY"},
	}
	pc.updateProxyName(res, &ProxyClient{}, 0, 0, false, nil, "", "", context.Background())

	name, _ := res.Proxy["name"].(string)
	if name != "🇺🇸 美国01｜CN2电信|HXY|2x" {
		t.Fatalf("未开 rename-node 时节点名 = %q", name)
	}

	res2 := &Result{
		Proxy: map[string]any{"name": name, "sub_tag": "HXY"},
	}
	pc.updateProxyName(res2, &ProxyClient{}, 0, 0, false, nil, "", "", context.Background())
	name2, _ := res2.Proxy["name"].(string)
	if name2 != name {
		t.Fatalf("未开 rename-node 时第二轮应保持稳定: %q", name2)
	}
}

// TestNameKeepTagDisabled 确认未配置 name-keep-regex 时行为与原来一致。
func TestNameKeepTagDisabled(t *testing.T) {
	withNameKeepConfig(t, &config.Config{
		RenameNode:        false,
		MediaCheckTimeout: 1,
	})

	pc := &ProxyChecker{knownSubTags: map[string]struct{}{}}
	res := &Result{
		Proxy: map[string]any{"name": "🇺🇸 美国01｜CN2电信 · 2x", "sub_tag": "HXY"},
	}
	pc.updateProxyName(res, &ProxyClient{}, 0, 0, false, nil, "", "", context.Background())

	name, _ := res.Proxy["name"].(string)
	if name != "🇺🇸 美国01｜CN2电信 · 2x|HXY" {
		t.Fatalf("未启用时应保持原样: %q", name)
	}
}

// TestNameKeepTagSurvivesStaleName 覆盖 use-last-result 的真实场景：
// all.yaml 里的同节点副本名字已被重命名（不含倍率），且它以更高优先级覆盖了
// 原订阅副本，此时仍要靠节点上记录的标注把倍率带回最终名字。
func TestNameKeepTagSurvivesStaleName(t *testing.T) {
	withNameKeepConfig(t, &config.Config{
		RenameNode:        true,
		MediaCheckTimeout: 1,
		NameKeepRegex:     []string{`(?i)\d+(?:\.\d+)?x`},
	})

	pc := &ProxyChecker{knownSubTags: map[string]struct{}{}}
	res := &Result{
		Proxy: map[string]any{
			"name":                 "🇺🇸US²_1|850ms|0%|GM|YT|HXY|[原生|机房]",
			"sub_tag":              "HXY",
			proxyutils.KeepTagsKey: []any{"2x"},
		},
		Country:        "美国",
		CountryCodeTag: "US",
	}
	pc.updateProxyName(res, &ProxyClient{}, 0, 0, false, nil, "", "", context.Background())

	name, _ := res.Proxy["name"].(string)
	if !strings.HasSuffix(name, "|2x") || strings.Count(name, "2x") != 1 {
		t.Fatalf("旧名字覆盖后仍应保留倍率标注: %q", name)
	}
	if got := proxyutils.NodeKeepTags(res.Proxy); len(got) != 1 || got[0] != "2x" {
		t.Fatalf("节点字段应保留标注以便写入 all.yaml: %v", got)
	}
}
