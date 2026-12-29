package check

import (
	"testing"

	"github.com/sinspired/subs-check-pro/v3/config"
	proxyutils "github.com/sinspired/subs-check-pro/v3/proxy"
)

func TestAggregateSubAliveAttributionKeepsOriginsAcrossCarryover(t *testing.T) {
	oldListen := config.GlobalConfig.ListenPort
	oldStore := config.GlobalConfig.SubStorePort
	oldTags := config.GlobalConfig.SpeedTestSkipTags
	config.GlobalConfig.ListenPort = ":8199"
	config.GlobalConfig.SubStorePort = ":8299"
	config.GlobalConfig.SpeedTestSkipTags = []string{"nospeed"}
	proxyutils.RefreshSkipSpeedMarkers()
	defer func() {
		config.GlobalConfig.ListenPort = oldListen
		config.GlobalConfig.SubStorePort = oldStore
		config.GlobalConfig.SpeedTestSkipTags = oldTags
		proxyutils.RefreshSkipSpeedMarkers()
	}()

	lastURL := "http://127.0.0.1:8199/all.yaml#LastResult"
	historyURL := "http://127.0.0.1:8199/history.yaml#History"
	hxyURL := "https://sub.example.com/hxy#HXY#nospeed"
	xiuyunURL := "https://sub.example.com/xy#秀云"
	untaggedURL := "https://sub.example.com/plain"

	node := func(subURL, tag string) Result {
		p := map[string]any{"name": "n", "sub_url": subURL}
		if tag != "" {
			p["sub_tag"] = tag
		}
		return Result{Proxy: p}
	}

	results := []Result{
		// 本轮直接存活：HXY 2、秀云 1（旧格式原始 fragment 也要被清理）、无标签 1
		node(hxyURL, "HXY"),
		node(hxyURL, "HXY"),
		node(xiuyunURL, "秀云#nospeed"),
		node(untaggedURL, ""),
		// LastResult 续存：原有纯标签 HXY 3、秀云 4，以及无真实来源占位 1
		node(lastURL, "HXY"),
		node(lastURL, "HXY"),
		node(lastURL, "HXY"),
		node(lastURL, "秀云"),
		node(lastURL, "秀云"),
		node(lastURL, "秀云"),
		node(lastURL, "秀云"),
		node(lastURL, "LastResult"),
		// History 续存：HXY 1、秀云 1
		node(historyURL, "HXY"),
		node(historyURL, "秀云"),
		// 失败/非存活结果没有 Proxy，不参与统计
		{},
	}

	attr := aggregateSubAliveAttribution(results)

	if got := attr.AliveByTag["HXY"]; got != 6 {
		t.Fatalf("AliveByTag[HXY] = %d, want 6 (2 direct + 4 carried)", got)
	}
	if got := attr.AliveByTag["秀云"]; got != 6 {
		t.Fatalf("AliveByTag[秀云] = %d, want 6 (1 direct + 5 carried)", got)
	}
	if got := attr.CarryByTag["HXY"]; got != 4 {
		t.Fatalf("CarryByTag[HXY] = %d, want 4 (3 LastResult + 1 History)", got)
	}
	if got := attr.CarryByTag["秀云"]; got != 5 {
		t.Fatalf("CarryByTag[秀云] = %d, want 5 (4 LastResult + 1 History)", got)
	}

	lastOrigins := attr.OriginsByURL[lastURL]
	if lastOrigins["HXY"] != 3 || lastOrigins["秀云"] != 4 || lastOrigins[untaggedAliveSource] != 1 {
		t.Fatalf("LastResult origins = %v, want HXY=3 秀云=4 未标记来源=1", lastOrigins)
	}
	if got, want := sumOriginCounts(lastOrigins), 8; got != want {
		t.Fatalf("LastResult origins 合计 = %d, want %d", got, want)
	}

	historyOrigins := attr.OriginsByURL[historyURL]
	if historyOrigins["HXY"] != 1 || historyOrigins["秀云"] != 1 {
		t.Fatalf("History origins = %v, want HXY=1 秀云=1", historyOrigins)
	}
	if got, want := sumOriginCounts(historyOrigins), 2; got != want {
		t.Fatalf("History origins 合计 = %d, want %d", got, want)
	}

	// 无标签订阅不能靠猜测分摊：既不计入任何标签桶，也不会进入 origins 以外的桶。
	if _, ok := attr.AliveByTag[""]; ok {
		t.Fatalf("empty tag must not become a real source bucket: %v", attr.AliveByTag)
	}
}

func sumOriginCounts(m map[string]int) int {
	n := 0
	for _, v := range m {
		n += v
	}
	return n
}

func TestFormatQuotedIntMapInlineEscapesTagKeys(t *testing.T) {
	got := formatQuotedIntMapInline(map[string]int{
		"秀云":     4,
		"HXY":    6,
		"a:b#c":  1,
		"未标记来源": 1,
	})
	want := `{ "HXY": 6, "秀云": 4, "a:b#c": 1, "未标记来源": 1 }`
	if got != want {
		t.Fatalf("formatQuotedIntMapInline = %s, want %s", got, want)
	}
	if got := formatQuotedIntMapInline(nil); got != "{}" {
		t.Fatalf("empty map = %s, want {}", got)
	}
}
