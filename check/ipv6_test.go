package check

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/metacubex/mihomo/constant"
	"github.com/sinspired/subs-check-pro/v3/config"
)

func TestIPv6NormalizeTargets(t *testing.T) {
	got := normalizeIPv6ProbeTargetList([]string{"  ", " https://a.example/x ", ""})
	if len(got) != 1 || got[0] != "https://a.example/x" {
		t.Fatalf("normalizeIPv6ProbeTargetList() = %#v, want [https://a.example/x]", got)
	}

	def := normalizeIPv6ProbeTargetList(nil)
	if len(def) != len(defaultIPv6ProbeTargets) {
		t.Fatalf("default target count = %d, want %d", len(def), len(defaultIPv6ProbeTargets))
	}
	if len(def) > 0 {
		original := def[0]
		def[0] = "changed"
		if defaultIPv6ProbeTargets[0] != original {
			t.Fatal("normalizeIPv6ProbeTargetList() 返回了默认目标切片本身，修改会污染全局")
		}
	}
}

func TestIPv6PrepareLiteralTargets(t *testing.T) {
	targets, err := prepareIPv6ProbeTargets(context.Background(), []string{
		"https://[2606:4700:4700::1111]/",
		"  https://[2606:4700:4700::1111]/  ",
		"https://[2001:4860:4860::8888]:8443/path",
	})
	if err != nil {
		t.Fatalf("prepareIPv6ProbeTargets() error = %v", err)
	}
	if len(targets) != 2 {
		t.Fatalf("targets count = %d, want 2 (dedupe identical URL)", len(targets))
	}
	if targets[0].Addr != netip.MustParseAddr("2606:4700:4700::1111") {
		t.Fatalf("targets[0].Addr = %v, want 2606:4700:4700::1111", targets[0].Addr)
	}
	if targets[0].Host != "2606:4700:4700::1111" {
		t.Fatalf("targets[0].Host = %q, want 2606:4700:4700::1111", targets[0].Host)
	}
	if targets[0].RawURL != "https://[2606:4700:4700::1111]/" {
		t.Fatalf("targets[0].RawURL = %q, 未保留原始 URL", targets[0].RawURL)
	}
	if targets[1].Addr != netip.MustParseAddr("2001:4860:4860::8888") {
		t.Fatalf("targets[1].Addr = %v, want 2001:4860:4860::8888", targets[1].Addr)
	}
}

func TestIPv6PrepareRejectsInvalidTargets(t *testing.T) {
	cases := []string{
		"ftp://[2606:4700:4700::1111]/",
		"https:///missing-host",
		"https://1.1.1.1/",
		"://bad-url",
		"https://[2606:4700:4700::1111]:notaport/",
		"https://[2001::1]/", // Teredo/DNS 污染伪造地址
	}
	for _, raw := range cases {
		if _, err := prepareIPv6ProbeTargets(context.Background(), []string{raw}); err == nil {
			t.Errorf("prepareIPv6ProbeTargets(%q) 应返回错误但成功了", raw)
		}
	}
}

func TestIPv6DialMetadataUsesLiteralDstIP(t *testing.T) {
	targetIP := netip.MustParseAddr("2a06:98c1:3121::3")
	targets := []ipv6ProbeTarget{
		{RawURL: "https://pxxl.app/", Host: "pxxl.app", Addr: targetIP},
	}

	md, err := newIPv6DialMetadata(targets, "pxxl.app:443")
	if err != nil {
		t.Fatalf("newIPv6DialMetadata(hostname) error = %v", err)
	}
	if md.Host != "" {
		t.Fatalf("md.Host = %q, want empty（不能把域名交给节点重新解析）", md.Host)
	}
	if md.DstIP != targetIP {
		t.Fatalf("md.DstIP = %v, want %v", md.DstIP, targetIP)
	}
	if md.DstPort != 443 {
		t.Fatalf("md.DstPort = %d, want 443", md.DstPort)
	}
	if md.AddrType() != constant.AtypIPv6 {
		t.Fatalf("md.AddrType() = %v, want AtypIPv6", md.AddrType())
	}

	literal, err := newIPv6DialMetadata(targets, "[2606:4700:4700::1111]:8443")
	if err != nil {
		t.Fatalf("newIPv6DialMetadata(literal) error = %v", err)
	}
	if literal.Host != "" || literal.DstIP != netip.MustParseAddr("2606:4700:4700::1111") || literal.DstPort != 8443 {
		t.Fatalf("literal metadata = {Host:%q DstIP:%v DstPort:%d}", literal.Host, literal.DstIP, literal.DstPort)
	}
	if literal.AddrType() != constant.AtypIPv6 {
		t.Fatalf("literal.AddrType() = %v, want AtypIPv6", literal.AddrType())
	}

	if _, err := newIPv6DialMetadata(targets, "unknown.example:443"); err == nil {
		t.Fatal("未注册的目标主机名应返回错误")
	}
	if _, err := newIPv6DialMetadata(targets, "1.1.1.1:443"); err == nil {
		t.Fatal("IPv4 字面量不满足强制 IPv6，应返回错误")
	}
}

func TestIPv6ProbeRequiresAllTargets(t *testing.T) {
	targets := []ipv6ProbeTarget{
		{RawURL: "https://t1.example/", Host: "t1.example"},
		{RawURL: "https://t2.example/", Host: "t2.example"},
	}

	ok, passed := probeIPv6Concurrent(context.Background(), targets, time.Second,
		func(ctx context.Context, target ipv6ProbeTarget) (int, error) {
			if target.Host == "t1.example" {
				return http.StatusOK, nil
			}
			return 0, errors.New("dial tcp6: network is unreachable")
		})
	if ok || !passed[0] || passed[1] {
		t.Fatalf("一目标失败时应整体失败: ok=%v passed=%v", ok, passed)
	}

	ok, passed = probeIPv6Concurrent(context.Background(), targets, time.Second,
		func(ctx context.Context, target ipv6ProbeTarget) (int, error) {
			// 403 质询页/302 跳转也证明 IPv6 传输可达
			if target.Host == "t1.example" {
				return http.StatusForbidden, nil
			}
			return http.StatusFound, nil
		})
	if !ok || !passed[0] || !passed[1] {
		t.Fatalf("全部返回 2xx-4xx 应通过: ok=%v passed=%v", ok, passed)
	}

	ok, passed = probeIPv6Concurrent(context.Background(), targets, time.Second,
		func(ctx context.Context, target ipv6ProbeTarget) (int, error) {
			if target.Host == "t1.example" {
				return http.StatusOK, nil
			}
			return http.StatusInternalServerError, nil
		})
	if ok || !passed[0] || passed[1] {
		t.Fatalf("5xx 不应算通过: ok=%v passed=%v", ok, passed)
	}

	ok, passed = probeIPv6Concurrent(context.Background(), targets, 30*time.Millisecond,
		func(ctx context.Context, target ipv6ProbeTarget) (int, error) {
			<-ctx.Done()
			return 0, ctx.Err()
		})
	if ok || passed[0] || passed[1] {
		t.Fatalf("超时应整体失败: ok=%v passed=%v", ok, passed)
	}

	ok, passed = probeIPv6Concurrent(context.Background(), nil, time.Second,
		func(ctx context.Context, target ipv6ProbeTarget) (int, error) { return http.StatusOK, nil })
	if ok || len(passed) != 0 {
		t.Fatalf("空目标列表必须失败: ok=%v passed=%v", ok, passed)
	}
}

func TestIPv6TagStripAndAppend(t *testing.T) {
	if !reSegIPv6Tag.MatchString("V6✓") || reSegIPv6Tag.MatchString("V6") {
		t.Fatal("reSegIPv6Tag 只应匹配 V6✓")
	}
	if got := stripTrailingGeneratedTags("Node|V6✓", "", nil); got != "Node" {
		t.Fatalf("stripTrailingGeneratedTags() = %q, want Node", got)
	}
	if got := stripTrailingGeneratedTags("Node|V6✓|1.2MB/s", "", nil); got != "Node" {
		t.Fatalf("stripTrailingGeneratedTags() = %q, want Node", got)
	}

	oldCfg := config.GlobalConfig
	defer func() { config.GlobalConfig = oldCfg }()
	config.GlobalConfig = &config.Config{
		RenameNode:        false,
		MediaCheckTimeout: 1,
		ISPCheck:          true,
		IPv6Check:         true,
		IPv6CheckTimeout:  5,
	}

	pc := &ProxyChecker{knownSubTags: map[string]struct{}{}}
	res := &Result{
		Proxy:  map[string]any{"name": "PlainNode", "sub_tag": "秀云"},
		ISPTag: "[广播|机房]",
		IPv6OK: true,
	}
	pc.updateProxyName(res, &ProxyClient{}, 0, 0, false, nil, "", "", context.Background())
	name, _ := res.Proxy["name"].(string)
	if name != "PlainNode|秀云|[广播|机房]|V6✓" {
		t.Fatalf("带 V6✓ 的节点名 = %q, want PlainNode|秀云|[广播|机房]|V6✓", name)
	}
	if strings.Count(name, "V6✓") != 1 {
		t.Fatalf("V6✓ 应恰好出现一次: %q", name)
	}
	// 下一轮探测失败（IPv6OK=false）时，旧生成标签应被完整剥掉，不会残留旧的 V6✓。
	res2 := &Result{
		Proxy:  map[string]any{"name": name, "sub_tag": "秀云"},
		ISPTag: "[广播|机房]",
		IPv6OK: false,
	}
	pc.updateProxyName(res2, &ProxyClient{}, 0, 0, false, nil, "", "", context.Background())
	name2, _ := res2.Proxy["name"].(string)
	if name2 != "PlainNode|秀云|[广播|机房]" {
		t.Fatalf("剥离旧 V6✓ 后节点名 = %q, want PlainNode|秀云|[广播|机房]", name2)
	}
}
