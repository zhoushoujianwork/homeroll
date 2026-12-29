package media

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/zhoushoujianwork/rollmori/core/internal/domain"
)

type keywordTagRule struct {
	tag      string
	keywords []string
}

var ruleTagMatchers = []keywordTagRule{
	{
		tag: "证件",
		keywords: []string{
			"身份证", "护照", "驾驶证", "行驶证", "社保", "医保", "户口", "签证",
			"营业执照", "毕业证", "学位证", "结婚证", "房产证", "不动产", "证件",
			"idcard", "id_card", "passport", "visa", "driver_license", "certificate",
		},
	},
	{
		tag: "票据账单",
		keywords: []string{
			"发票", "账单", "小票", "收据", "订单", "行程单", "登机牌",
			"火车票", "机票", "付款", "转账", "报销",
			"invoice", "receipt", "bill", "ticket",
		},
	},
	{
		tag: "快递物流",
		keywords: []string{
			"快递", "运单", "取件码", "顺丰", "菜鸟",
		},
	},
	{
		tag: "文档白板",
		keywords: []string{
			"合同", "协议", "白板", "架构", "流程图",
			"benchmark", "diagram", "schema", "slide", "ppt", "文档", "报告",
		},
	},
}

// InferRuleTags derives instant cross-platform content and media tags from filename, parent folder path,
// mediaType, and category without requiring ML models or OS-specific frameworks.
func InferRuleTags(originalName, uri string, mediaType domain.MediaType, category domain.AssetCategory) []string {
	lowerName := strings.ToLower(strings.TrimSpace(originalName))
	parentPath := ""
	if trimmedURI := strings.TrimSpace(uri); trimmedURI != "" {
		if idx := strings.Index(trimmedURI, "://"); idx >= 0 {
			rest := trimmedURI[idx+3:]
			if slash := strings.LastIndex(rest, "/"); slash > 0 {
				parentPath = rest[:slash]
			}
		} else {
			dir := filepath.Dir(trimmedURI)
			if dir != "." && dir != "/" && dir != `\` {
				parentPath = dir
			}
		}
	}
	combined := strings.ToLower(originalName + " " + parentPath)

	seen := map[string]struct{}{}
	add := func(tag string) {
		if tag == "" {
			return
		}
		seen[tag] = struct{}{}
	}

	for _, rule := range ruleTagMatchers {
		for _, kw := range rule.keywords {
			if strings.Contains(combined, kw) {
				add(rule.tag)
				break
			}
		}
	}

	if category == domain.CategoryScreenshot ||
		strings.Contains(lowerName, "screenshot") ||
		strings.Contains(lowerName, "screen shot") ||
		strings.Contains(lowerName, "截屏") ||
		strings.Contains(lowerName, "屏幕快照") ||
		strings.Contains(lowerName, "截图") {
		add("截图")
		// A messaging app can also export camera photos. Require screenshot
		// evidence before using its folder as a chat hint.
		for _, kw := range []string{"微信", "wechat", "聊天", "chat_", "qq_"} {
			if strings.Contains(combined, kw) {
				add("聊天截图")
				break
			}
		}
	}

	switch mediaType {
	case domain.MediaVideo:
		add("视频")
	case domain.MediaRAW:
		add("RAW 原片")
	case domain.MediaPanorama360:
		add("全景")
	}

	if len(seen) == 0 {
		return nil
	}
	out := make([]string, 0, len(seen))
	for tag := range seen {
		out = append(out, tag)
	}
	sort.Strings(out)
	return out
}
