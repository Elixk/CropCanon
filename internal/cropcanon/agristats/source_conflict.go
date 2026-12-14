package agristats

import (
	"slices"
	"strings"
)

// The 2010–2022 source repeats production and area for these 47 rows.
// China in the same catalog has separate provenance. Retire this restriction
// only after validating the replacement source, not merely reloading the CSV.
var repeatedCaneRegions = strings.Fields("巴西 印度 泰国 巴基斯坦 墨西哥 哥伦比亚 澳大利亚 危地马拉 美国 印度尼西亚 菲律宾 阿根廷 古巴 越南 埃及 南非 缅甸 秘鲁 厄瓜多尔 伊朗 萨尔瓦多 肯尼亚 玻利维亚 尼加拉瓜 巴拉圭 斯威士兰 洪都拉斯 多米尼加 尼泊尔 赞比亚 孟加拉国 哥斯达黎加 毛里求斯 乌干达 津巴布韦 委内瑞拉 马达加斯加 坦桑尼亚 马拉维 莫桑比克 巴拿马 圭亚那 刚果(金) 老挝 科特迪瓦 日本 斐济")

func conflictsWithCaneSource(plan *QueryPlan, owners map[MetricKind]metricOwner, regions []string) bool {
	if len(plan.Years) > 0 {
		if !slices.Contains(plan.Years, 2021) && !slices.Contains(plan.Years, 2022) {
			return false
		}
	} else if plan.YearStart > 2022 || (plan.YearEnd > 0 && plan.YearEnd < 2021) {
		return false
	}
	if len(regions) > 0 && !slices.ContainsFunc(regions, func(r string) bool {
		return slices.Contains(repeatedCaneRegions, r)
	}) {
		return false
	}
	global := func(t *TableSpec) bool { return t != nil && t.Name == "fao_global_sugarcane" }
	for kind, owner := range owners {
		if ((kind == MetricArea || kind == MetricProduction) && global(owner.Table)) ||
			global(owner.DerivedArea) || global(owner.DerivedProd) {
			return true
		}
	}
	return false
}
