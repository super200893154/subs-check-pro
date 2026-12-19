package check

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/metacubex/mihomo/constant"
	"github.com/sinspired/subs-check-pro/v3/config"
)

// defaultIPv6ProbeTimeout 是未配置 ipv6-check-timeout（或非法值）时的每目标超时。
const defaultIPv6ProbeTimeout = 5 * time.Second

// defaultIPv6ProbeTargets 是开启探测但未给出目标列表时使用的通用 IPv6 目标。
// 不选 ipv6.google.com：其 AAAA 在国内公共 DNS 上会被污染成 Teredo 保留地址
// 2001::1；dns.google 的 AAAA（2001:4860:4860::8888/8844）在同等 DNS 下解析正常。
var defaultIPv6ProbeTargets = []string{
	"https://dns.google/",
	"https://ipv6.icanhazip.com/",
}

// teredoPrefix 是 Teredo 隧道前缀（2001:0000::/32）。国内 DNS 污染常把被墙域名
// 的 AAAA 伪造成 2001::1；这类保留/隧道地址不是真实公网 IPv6 出口，必须排除，
// 否则探测目标会变成一个永远不可达的错误地址，导致所有节点都被判 IPv6 不可用。
var teredoPrefix = netip.MustParsePrefix("2001::/32")

// ipv6ProbeTarget 是单个探测目标：RawURL 保留原始域名用于 URL、Host 与 SNI；
// Addr 是容器侧解析出的 AAAA，实际经节点连接时强制使用这个 IPv6 字面量。
type ipv6ProbeTarget struct {
	RawURL string
	Host   string
	Addr   netip.Addr
}

// normalizeIPv6ProbeTargetList 去掉空白项；结果为空时返回内置默认目标的副本。
func normalizeIPv6ProbeTargetList(input []string) []string {
	cleaned := make([]string, 0, len(input))
	for _, raw := range input {
		if trimmed := strings.TrimSpace(raw); trimmed != "" {
			cleaned = append(cleaned, trimmed)
		}
	}
	if len(cleaned) == 0 {
		return append([]string(nil), defaultIPv6ProbeTargets...)
	}
	return cleaned
}

// prepareIPv6ProbeTargets 解析并校验本轮全部目标（一轮只做一次）。
// 任一目标非法或解析不出 AAAA 都返回错误，由调用方放弃本轮探测（失败关闭，不打正向标签）。
func prepareIPv6ProbeTargets(ctx context.Context, input []string) ([]ipv6ProbeTarget, error) {
	rawTargets := normalizeIPv6ProbeTargetList(input)
	lookupCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	targets := make([]ipv6ProbeTarget, 0, len(rawTargets))
	seen := make(map[string]struct{}, len(rawTargets))
	for _, raw := range rawTargets {
		u, err := url.Parse(raw)
		if err != nil {
			return nil, fmt.Errorf("解析 IPv6 探测目标 %q 失败: %w", raw, err)
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			return nil, fmt.Errorf("IPv6 探测目标 %q 仅支持 http/https", raw)
		}
		host := u.Hostname()
		if host == "" {
			return nil, fmt.Errorf("IPv6 探测目标 %q 缺少主机名", raw)
		}
		key := u.String()
		if _, ok := seen[key]; ok {
			continue
		}
		addr, err := resolveIPv6Target(lookupCtx, host)
		if err != nil {
			return nil, fmt.Errorf("IPv6 探测目标 %q: %w", raw, err)
		}
		seen[key] = struct{}{}
		targets = append(targets, ipv6ProbeTarget{RawURL: raw, Host: host, Addr: addr})
	}
	if len(targets) == 0 {
		return nil, fmt.Errorf("IPv6 探测目标列表为空")
	}
	return targets, nil
}

// isUsablePublicIPv6 过滤掉不属于正常公网 IPv6 端点的地址：非 IPv6、非全局单播、
// 私网/环回/链路本地，以及 Teredo 隧道前缀（DNS 污染伪造的 2001::1 即属此类）。
func isUsablePublicIPv6(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.Is6() || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	return !teredoPrefix.Contains(ip)
}

// resolveIPv6Target 解析主机的 IPv6 地址：字面量直接校验；域名查 AAAA 取首个可用公网地址。
func resolveIPv6Target(ctx context.Context, host string) (netip.Addr, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		if !isUsablePublicIPv6(ip) {
			return netip.Addr{}, fmt.Errorf("地址 %s 不是可用的公网 IPv6（保留/隧道地址不可用）", host)
		}
		return ip.Unmap(), nil
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip6", host)
	if err != nil {
		return netip.Addr{}, fmt.Errorf("解析 %s 的 AAAA 失败: %w", host, err)
	}
	for _, ip := range ips {
		if isUsablePublicIPv6(ip) {
			return ip.Unmap(), nil
		}
	}
	return netip.Addr{}, fmt.Errorf("%s 没有可用的公网 IPv6 AAAA 记录（已忽略保留/隧道地址，可能是 DNS 污染，请更换探测目标）", host)
}

// newIPv6DialMetadata 根据 Transport 传入的 addr（主机名:端口）构造强制 IPv6 字面量
// 的拨号元数据：Host 置空、DstIP 填预解析的 AAAA，这样 mihomo 的节点会收到
// AtypIPv6 目标地址，而不是再按域名由节点自行解析（那样可能回退到 IPv4）。
func newIPv6DialMetadata(targets []ipv6ProbeTarget, addr string) (*constant.Metadata, error) {
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	port, err := strconv.ParseUint(portStr, 10, 16)
	if err != nil {
		return nil, fmt.Errorf("IPv6 探测目标端口非法 %q: %w", portStr, err)
	}
	var ip netip.Addr
	if literal, err := netip.ParseAddr(host); err == nil {
		ip = literal.Unmap()
	} else {
		for i := range targets {
			if strings.EqualFold(targets[i].Host, host) {
				ip = targets[i].Addr.Unmap()
				break
			}
		}
	}
	if !ip.Is6() {
		return nil, fmt.Errorf("未找到 %q 的 IPv6 探测地址", host)
	}
	return &constant.Metadata{
		Host:    "",
		DstIP:   ip,
		DstPort: uint16(port),
	}, nil
}

// ipv6ProbeStatusOK：成功收到 HTTP 响应且状态码 <500 即视为 IPv6 传输可达。
// 403 的 Cloudflare 质询页也算（证明 TCP/TLS/HTTP 已到达站点），5xx 或 1xx 不算。
func ipv6ProbeStatusOK(status int, err error) bool {
	return err == nil && status >= 200 && status < 500
}

// probeIPv6Concurrent 并发探测全部目标；只有全部目标都成功才返回 true。
// 每个目标单独超时；返回的 passed 与 targets 一一对应。
func probeIPv6Concurrent(ctx context.Context, targets []ipv6ProbeTarget, timeout time.Duration, probe func(context.Context, ipv6ProbeTarget) (int, error)) (bool, []bool) {
	passed := make([]bool, len(targets))
	if len(targets) == 0 {
		return false, passed
	}
	if timeout <= 0 {
		timeout = defaultIPv6ProbeTimeout
	}
	var okCount atomic.Int64
	var wg sync.WaitGroup
	for i := range targets {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			tctx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			status, err := probe(tctx, targets[i])
			if !ipv6ProbeStatusOK(status, err) {
				return
			}
			passed[i] = true
			okCount.Add(1)
		}(i)
	}
	wg.Wait()
	return okCount.Load() == int64(len(targets)), passed
}

// initIPv6Probe 在每轮检测开始时准备探测参数与目标；关闭或目标解析失败时不探测。
func (pc *ProxyChecker) initIPv6Probe() {
	cfg := config.GlobalConfig
	timeout := time.Duration(cfg.IPv6CheckTimeout) * time.Second
	if timeout <= 0 {
		timeout = defaultIPv6ProbeTimeout
	}
	pc.ipv6Timeout = timeout
	if !cfg.IPv6Check {
		return
	}

	targets, err := prepareIPv6ProbeTargets(context.Background(), cfg.IPv6CheckTargets)
	if err != nil {
		slog.Error("IPv6 探测目标准备失败，本轮跳过 IPv6 探测（不产出 V6✓ 标签）", "error", err)
		return
	}
	pc.ipv6Targets = targets
	pc.ipv6TargetPassed = make([]int64, len(targets))
	descs := make([]string, 0, len(targets))
	for _, target := range targets {
		descs = append(descs, fmt.Sprintf("%s=[%s]", target.Host, target.Addr.String()))
	}
	slog.Info("IPv6 出口探测已启用",
		"目标数", len(targets),
		"目标", strings.Join(descs, ", "),
		"每目标超时", timeout.String(),
	)
}

// probeIPv6Node 经当前节点的 Client 强制用 IPv6 字面量访问全部目标。
// 复用该节点的 mihomo 通道与拨号/流量统计，不经过节点自身对目标域名的解析。
func (pc *ProxyChecker) probeIPv6Node(job *ProxyJob) (bool, []bool) {
	client := job.Client
	transport := &http.Transport{
		DialContext: func(reqCtx context.Context, network, addr string) (net.Conn, error) {
			metadata, err := newIPv6DialMetadata(pc.ipv6Targets, addr)
			if err != nil {
				return nil, err
			}
			return client.dialDestination(reqCtx, metadata)
		},
		ForceAttemptHTTP2:   false,
		DisableKeepAlives:   true,
		IdleConnTimeout:     5 * time.Second,
		TLSHandshakeTimeout: pc.ipv6Timeout,
	}
	defer transport.CloseIdleConnections()

	httpClient := &http.Client{
		Transport: transport,
		Timeout:   pc.ipv6Timeout,
		// 只验第一跳：重定向目标可能只有 A 记录，不能因此误杀 IPv6 可达的节点。
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	nodeName := ""
	if client.mProxy != nil {
		nodeName = client.mProxy.Name()
	}

	started := time.Now()
	ok, passed := probeIPv6Concurrent(context.Background(), pc.ipv6Targets, pc.ipv6Timeout,
		func(ctx context.Context, target ipv6ProbeTarget) (int, error) {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.RawURL, nil)
			if err != nil {
				return 0, err
			}
			req.Header.Set("User-Agent", "subs-check-pro-ipv6-probe/1.0")
			resp, err := httpClient.Do(req)
			if err != nil {
				slog.Debug("IPv6 探测失败", "Name", nodeName, "target", target.RawURL, "error", err)
				return 0, err
			}
			// 读少量 body 并关闭即可完成这次事务；状态码是否算通过由 probeIPv6StatusOK 决定。
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			if !ipv6ProbeStatusOK(resp.StatusCode, nil) {
				slog.Debug("IPv6 探测目标状态码不可用", "Name", nodeName, "target", target.RawURL, "status", resp.StatusCode)
			}
			return resp.StatusCode, nil
		})
	slog.Debug("IPv6 探测结果", "Name", nodeName, "ok", ok, "耗时", time.Since(started).String(), "passed", passed)
	return ok, passed
}
