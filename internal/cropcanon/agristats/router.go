package agristats

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// ParsedIntent is the deterministic structured interpretation of a natural-
// language agricultural statistics query.
type ParsedIntent struct {
	RawQuery            string
	Matched             bool
	Reason              string // Non-empty diagnostic when Matched == false
	Crop                string
	Scope               TableScope
	Regions             []string
	Provinces           []string
	Countries           []string
	CrossScopeCountries []string // Non-empty when comparing Chinese province(s) against foreign country(ies)
	ASEANRequested      bool
	ProvinceCue         bool
	GlobalCue           bool
	Metrics             []MetricKind
	TargetUnits         map[MetricKind]Unit
	Operation           QueryOperation
	AggFunc             string // SUM | AVG (only when Operation == OpAggregate)
	SortAsc             bool
	YearStart           int
	YearEnd             int
	Years               []int
	RecentYears         int
	UseBetween          bool
	Limit               int
	ExplicitLimit       bool
	BenchmarkJoined     bool
}

type aliasEntry struct {
	Canonical string
	Aliases   []string // Matched longest-first
}

var cropDictionary = []aliasEntry{
	{Canonical: "sugarcane", Aliases: []string{"saccharum officinarum", "sugar cane", "sugarcane", "saccharum", "糖料蔗", "甘蔗", "果蔗", "蔗糖原料"}},
	{Canonical: "sugarbeet", Aliases: []string{"beta vulgaris", "sugar beet", "sugarbeet", "糖用甜菜", "甜菜"}},
	{Canonical: "sugar_crops", Aliases: []string{"sugar crops", "sugar crop", "糖料作物", "糖料总计", "糖料"}},
	{Canonical: "rice", Aliases: []string{"oryza sativa", "paddy rice", "水稻", "稻谷", "籼稻", "粳稻", "rice", "paddy"}},
	{Canonical: "wheat", Aliases: []string{"triticum aestivum", "winter wheat", "spring wheat", "冬小麦", "春小麦", "小麦", "wheat"}},
	{Canonical: "maize", Aliases: []string{"zea mays", "maize", "corn", "玉米", "苞米"}},
	{Canonical: "soybean", Aliases: []string{"glycine max", "soybeans", "soybean", "soy", "大豆", "黄豆"}},
	{Canonical: "cassava", Aliases: []string{"manihot esculenta", "cassava", "木薯"}},
	{Canonical: "cotton", Aliases: []string{"gossypium", "cotton", "棉花"}},
	{Canonical: "rapeseed", Aliases: []string{"brassica napus", "rapeseed", "canola", "油菜籽", "油菜", "菜籽"}},
	{Canonical: "peanut", Aliases: []string{"arachis hypogaea", "groundnut", "peanut", "花生"}},
	{Canonical: "tea", Aliases: []string{"camellia sinensis", "茶叶", "tea"}},
}

var chinaProvinceDictionary = []aliasEntry{
	{Canonical: "广西", Aliases: []string{"广西壮族自治区", "广西省", "广西", "guangxi"}},
	{Canonical: "云南", Aliases: []string{"云南省", "云南", "yunnan"}},
	{Canonical: "广东", Aliases: []string{"广东省", "广东", "guangdong"}},
	{Canonical: "海南", Aliases: []string{"海南省", "海南", "hainan"}},
	{Canonical: "福建", Aliases: []string{"福建省", "福建", "fujian"}},
	{Canonical: "四川", Aliases: []string{"四川省", "四川", "sichuan"}},
	{Canonical: "贵州", Aliases: []string{"贵州省", "贵州", "guizhou"}},
	{Canonical: "湖南", Aliases: []string{"湖南省", "湖南", "hunan"}},
	{Canonical: "江西", Aliases: []string{"江西省", "江西", "jiangxi"}},
	{Canonical: "浙江", Aliases: []string{"浙江省", "浙江", "zhejiang"}},
	{Canonical: "新疆", Aliases: []string{"新疆维吾尔自治区", "新疆", "xinjiang"}},
	{Canonical: "黑龙江", Aliases: []string{"黑龙江省", "黑龙江", "heilongjiang"}},
	{Canonical: "河南", Aliases: []string{"河南省", "河南", "henan"}},
	{Canonical: "山东", Aliases: []string{"山东省", "山东", "shandong"}},
	{Canonical: "江苏", Aliases: []string{"江苏省", "江苏", "jiangsu"}},
	{Canonical: "安徽", Aliases: []string{"安徽省", "安徽", "anhui"}},
	{Canonical: "湖北", Aliases: []string{"湖北省", "湖北", "hubei"}},
	{Canonical: "河北", Aliases: []string{"河北省", "河北", "hebei"}},
	{Canonical: "辽宁", Aliases: []string{"辽宁省", "辽宁", "liaoning"}},
	{Canonical: "吉林", Aliases: []string{"吉林省", "吉林", "jilin"}},
	{Canonical: "内蒙古", Aliases: []string{"内蒙古自治区", "内蒙古", "inner mongolia"}},
	{Canonical: "陕西", Aliases: []string{"陕西省", "陕西", "shaanxi"}},
	{Canonical: "山西", Aliases: []string{"山西省", "山西", "shanxi"}},
	{Canonical: "甘肃", Aliases: []string{"甘肃省", "甘肃", "gansu"}},
	{Canonical: "重庆", Aliases: []string{"重庆市", "重庆", "chongqing"}},
	{Canonical: "台湾", Aliases: []string{"台湾省", "台湾", "taiwan"}},
}

var aseanMemberDictionary = []aliasEntry{
	{Canonical: "泰国", Aliases: []string{"泰国", "thailand"}},
	{Canonical: "越南", Aliases: []string{"越南", "viet nam", "vietnam"}},
	{Canonical: "印度尼西亚", Aliases: []string{"印度尼西亚", "印尼", "indonesia"}},
	{Canonical: "菲律宾", Aliases: []string{"菲律宾", "philippines"}},
	{Canonical: "缅甸", Aliases: []string{"缅甸", "myanmar", "burma"}},
	{Canonical: "老挝", Aliases: []string{"老挝", "lao pdr", "laos"}},
	{Canonical: "柬埔寨", Aliases: []string{"柬埔寨", "cambodia"}},
	{Canonical: "马来西亚", Aliases: []string{"马来西亚", "大马", "malaysia"}},
	{Canonical: "新加坡", Aliases: []string{"新加坡", "singapore"}},
	{Canonical: "文莱", Aliases: []string{"文莱达鲁萨兰国", "文莱", "brunei"}},
}

var nonASEANCountryDictionary = []aliasEntry{
	{Canonical: "巴西", Aliases: []string{"巴西", "brazil"}},
	{Canonical: "印度", Aliases: []string{"印度", "india"}},
	{Canonical: "中国", Aliases: []string{"中国大陆", "中国", "我国", "全国", "china"}},
	{Canonical: "巴基斯坦", Aliases: []string{"巴基斯坦", "pakistan"}},
	{Canonical: "墨西哥", Aliases: []string{"墨西哥", "mexico"}},
	{Canonical: "哥伦比亚", Aliases: []string{"哥伦比亚", "colombia"}},
	{Canonical: "澳大利亚", Aliases: []string{"澳大利亚", "澳洲", "australia"}},
	{Canonical: "美国", Aliases: []string{"美利坚合众国", "美国", "united states", "usa"}},
	{Canonical: "古巴", Aliases: []string{"古巴", "cuba"}},
	{Canonical: "南非", Aliases: []string{"南非", "south africa"}},
	{Canonical: "危地马拉", Aliases: []string{"危地马拉", "guatemala"}},
	{Canonical: "阿根廷", Aliases: []string{"阿根廷", "argentina"}},
	{Canonical: "俄罗斯", Aliases: []string{"俄罗斯", "russia"}},
	{Canonical: "乌克兰", Aliases: []string{"乌克兰", "ukraine"}},
	{Canonical: "日本", Aliases: []string{"日本", "japan"}},
	{Canonical: "韩国", Aliases: []string{"韩国", "south korea"}},
}

var compoundCountryAliases = map[string][]string{
	"中印巴": {"中国", "印度", "巴西"},
	"中巴印": {"中国", "巴西", "印度"},
	"印中巴": {"印度", "中国", "巴西"},
	"巴印中": {"巴西", "印度", "中国"},
	"中泰":  {"中国", "泰国"},
	"印巴":  {"印度", "巴西"},
}

// ASEANCanonicalMembers returns the 10 canonical ASEAN member country names.
func ASEANCanonicalMembers() []string {
	out := make([]string, len(aseanMemberDictionary))
	for i, e := range aseanMemberDictionary {
		out[i] = e.Canonical
	}
	return out
}

// IsASEANMember reports whether a canonical country name is an ASEAN member.
func IsASEANMember(canonical string) bool {
	for _, e := range aseanMemberDictionary {
		if e.Canonical == canonical {
			return true
		}
	}
	return false
}

// RegionLookupAliases returns lower-cased lookup aliases for a canonical region
// (province or country) so DuckDB WHERE predicates match both Chinese and
// English dataset encodings.
func RegionLookupAliases(canonical string) []string {
	seen := map[string]struct{}{}
	add := func(s string) {
		v := strings.ToLower(strings.TrimSpace(s))
		if v != "" {
			seen[v] = struct{}{}
		}
	}
	add(canonical)
	for _, dict := range [][]aliasEntry{chinaProvinceDictionary, aseanMemberDictionary, nonASEANCountryDictionary} {
		for _, e := range dict {
			if e.Canonical == canonical {
				for _, a := range e.Aliases {
					// Avoid matching generic national cues ("我国", "全国") against country column values.
					if a == "我国" || a == "全国" {
						continue
					}
					add(a)
				}
			}
		}
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

var (
	adHocFileRe = regexp.MustCompile(`(?i)(\.csv\b|\.xlsx\b|\.xls\b|上传的|临时表|实验表|这个文件|该文件|该表格|\bdataset\b)`)

	yearBetweenRe = regexp.MustCompile(`(?i)(?:between\s+|from\s+)?((?:19|20)\d{2})\s*(?:年)?\s*(?:[-–—~～]|至|到|and|to)\s*((?:19|20)\d{2})\s*(?:年)?`)
	recentYearsRe = regexp.MustCompile(`(?i)(?:近|最近|过去)\s*([0-9一二两三四五六七八九十]+)\s*年|(?:last|past|recent)\s+(\d+)\s+years?`)
	digitRunRe    = regexp.MustCompile(`\d+`)

	topNRe = regexp.MustCompile(`(?i)(?:排名前|前|top\s*|倒数第?|倒数|后)\s*([0-9一二两三四五六七八九十百]+)\s*(?:名|个|位|省|省份|国|国家|条|项)?`)
	// Also support "最高的3个省" / "最低的5个国家"
	extTopNRe = regexp.MustCompile(`(?i)(?:最高|最大|最多|最低|最小|最少)的\s*([0-9一二两三四五六七八九十]+)\s*(?:个|名|位|省|省份|国|国家)`)
)

type flatAlias struct {
	Alias     string
	Canonical string
	IsASCII   bool
}

func flattenAliases(dict []aliasEntry) []flatAlias {
	var all []flatAlias
	for _, e := range dict {
		for _, a := range e.Aliases {
			all = append(all, flatAlias{
				Alias:     strings.ToLower(a),
				Canonical: e.Canonical,
				IsASCII:   isASCIIWord(a),
			})
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if len(all[i].Alias) != len(all[j].Alias) {
			return len(all[i].Alias) > len(all[j].Alias)
		}
		return all[i].Alias < all[j].Alias
	})
	return all
}

func isASCIIWord(s string) bool {
	for _, r := range s {
		if r > 127 {
			return false
		}
	}
	return true
}

var (
	flatCrops      = flattenAliases(cropDictionary)
	flatProvinces  = flattenAliases(chinaProvinceDictionary)
	flatAllCountry = flattenAliases(append(append([]aliasEntry(nil), aseanMemberDictionary...), nonASEANCountryDictionary...))
)

// matchAliasesFromMasked finds all canonical entries present in lowerText,
// masking matched spans so shorter substrings (e.g., "印度" inside "印度尼西亚")
// never false-match.
func matchAliasesFromMasked(text string, aliases []flatAlias) ([]string, string) {
	buf := []byte(text)
	seen := map[string]bool{}
	var matched []string

	for _, item := range aliases {
		needle := item.Alias
		start := 0
		for {
			idx := strings.Index(string(buf[start:]), needle)
			if idx < 0 {
				break
			}
			pos := start + idx
			end := pos + len(needle)
			if item.IsASCII && !hasASCIIWordBoundary(string(buf), pos, end) {
				start = end
				continue
			}
			if !seen[item.Canonical] {
				seen[item.Canonical] = true
				matched = append(matched, item.Canonical)
			}
			for i := pos; i < end; i++ {
				buf[i] = ' '
			}
			start = end
		}
	}
	return matched, string(buf)
}

func hasASCIIWordBoundary(s string, start, end int) bool {
	if start > 0 && isASCIIAlphaNum(s[start-1]) {
		return false
	}
	if end < len(s) && isASCIIAlphaNum(s[end]) {
		return false
	}
	return true
}

func isASCIIAlphaNum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

// RouteQuery deterministically parses a user query and resolves target scope,
// crop, geographic filters, year range, metrics, unit conversions, operation,
// and dynamic LIMIT against the registered canonical catalog.
func RouteQuery(registry *Registry, rawQuery string) *ParsedIntent {
	intent := &ParsedIntent{
		RawQuery:    strings.TrimSpace(rawQuery),
		TargetUnits: make(map[MetricKind]Unit),
	}
	if registry == nil || registry.TableCount() == 0 {
		intent.Reason = "no canonical agristats tables registered"
		return intent
	}
	if intent.RawQuery == "" {
		intent.Reason = "empty query"
		return intent
	}
	if adHocFileRe.MatchString(intent.RawQuery) {
		intent.Reason = "ad-hoc uploaded file query routed to single-table fallback"
		return intent
	}

	lower := strings.ToLower(intent.RawQuery)

	// 1. Parse target units FIRST on a scratch copy so compound yield units
	// ("吨/公顷", "kg/mu") do not collide with standalone area/mass tokens.
	extractTargetUnits(lower, intent.TargetUnits)

	// 2. Parse metrics (and benchmark join cue).
	intent.Metrics, intent.BenchmarkJoined = extractMetrics(lower, intent.TargetUnits)

	// 3. Parse crop.
	crops, _ := matchAliasesFromMasked(lower, flatCrops)
	if len(crops) > 0 {
		intent.Crop = crops[0]
	}

	// 4. Parse geographic signals with strict disambiguation precedence:
	//    (a) Chinese provinces & provincial cues
	//    (b) ASEAN cues & ASEAN members
	//    (c) Compound country aliases ("中印巴") & countries
	intent.ProvinceCue = containsAny(lower,
		"各省", "分省", "省区", "省份", "省级", "主产省", "全省",
		"全国各省", "中国各省", "我国各省", "中国分省", "分省市",
		"provinces", "provincial", "province",
	)
	intent.ASEANRequested = containsAny(lower, "东盟", "东南亚", "asean", "southeast asia")
	intent.GlobalCue = containsAny(lower, "全球", "世界", "各国", "主要国家", "主产国", "国际", "global", "world", "countries")

	// Extract Chinese provinces first.
	provinces, maskedAfterProv := matchAliasesFromMasked(lower, flatProvinces)
	intent.Provinces = provinces

	// Expand compound country aliases before scanning individual country names.
	var countries []string
	seenCountry := map[string]bool{}
	maskedForCountries := maskedAfterProv
	compoundKeys := make([]string, 0, len(compoundCountryAliases))
	for k := range compoundCountryAliases {
		compoundKeys = append(compoundKeys, k)
	}
	sort.Slice(compoundKeys, func(i, j int) bool { return len(compoundKeys[i]) > len(compoundKeys[j]) })
	for _, ck := range compoundKeys {
		if strings.Contains(maskedForCountries, ck) {
			for _, c := range compoundCountryAliases[ck] {
				if !seenCountry[c] {
					seenCountry[c] = true
					countries = append(countries, c)
				}
			}
			maskedForCountries = strings.ReplaceAll(maskedForCountries, ck, " ")
		}
	}
	singleCountries, _ := matchAliasesFromMasked(maskedForCountries, flatAllCountry)
	for _, c := range singleCountries {
		if !seenCountry[c] {
			seenCountry[c] = true
			countries = append(countries, c)
		}
	}
	intent.Countries = countries

	// 5. Parse years and BETWEEN range.
	extractYears(lower, intent)

	// 6. Check statistical intent gating so non-statistical agricultural literature
	// questions (e.g. "甘蔗赤腐病的防治方法", "对比广西ROC22和桂糖42号的赤腐病抗性差异",
	// "甘蔗每公顷施氮多少kg？") do NOT falsely trigger agristats.
	hasDomainAnchor := intent.Crop != "" || len(intent.Provinces) > 0 || len(intent.Countries) > 0 ||
		intent.ProvinceCue || intent.ASEANRequested || intent.GlobalCue
	if len(intent.Metrics) == 0 || !hasDomainAnchor {
		intent.Reason = "query lacks canonical agricultural statistics metric or domain anchor"
		return intent
	}

	// 7. Resolve geographic scope with explicit precedence rules:
	//    Rule 1: China province OVERRIDES country alias ("中国"/"全国"/"我国"),
	//            while mixed province + foreign country queries retain both sides.
	//    Rule 2: ASEAN priority routing when ASEAN cue is present OR all
	//            mentioned countries are ASEAN members and an ASEAN table exists.
	//    Rule 3: Trade scope when trade metrics requested and trade table exists.
	//    Rule 4: Global country scope otherwise.
	intent.Scope, intent.Regions = resolveScopeAndRegions(registry, intent, lower)

	// 8. Verify registered tables can serve this crop & scope (including cross-scope legs).
	if !registrySupportsIntent(registry, intent) {
		intent.Reason = "no registered table matches requested crop and scope"
		return intent
	}

	// 9. Classify operation, sort direction, and dynamic LIMIT.
	classifyOperationAndLimit(lower, intent)

	intent.Matched = true
	return intent
}

func resolveScopeAndRegions(registry *Registry, intent *ParsedIntent, lower string) (TableScope, []string) {
	// Trade scope takes precedence if trade metrics are explicitly requested and a trade table exists.
	if hasTradeMetric(intent.Metrics) && hasScopeTable(registry, ScopeCropTrade, intent.Crop) {
		if len(intent.Countries) > 0 && len(intent.Provinces) > 0 {
			combined := append([]string(nil), intent.Provinces...)
			combined = append(combined, intent.Countries...)
			return ScopeCropTrade, combined
		}
		regions := nonEmptyOrFallback(intent.Countries, intent.Provinces)
		return ScopeCropTrade, regions
	}

	// Rule 1: China province OVERRIDES country alias ("中国"/"全国"/"我国").
	if len(intent.Provinces) > 0 || intent.ProvinceCue {
		var foreignCountries []string
		hasExplicitChinaComparison := containsAny(lower, "中泰", "中印巴", "中巴印", "印中巴", "巴印中", "中国和", "中国与", "中国、")
		for _, c := range intent.Countries {
			if c != "中国" || hasExplicitChinaComparison {
				foreignCountries = append(foreignCountries, c)
			}
		}
		hasNonChina := false
		for _, c := range intent.Countries {
			if c != "中国" {
				hasNonChina = true
				break
			}
		}
		if !hasNonChina {
			return ScopeChinaProvince, append([]string(nil), intent.Provinces...)
		}
		// Mixed Chinese province(s) + foreign country(ies): preserve BOTH sides via cross-scope UNION ALL.
		intent.CrossScopeCountries = foreignCountries
		combined := append([]string(nil), intent.Provinces...)
		combined = append(combined, foreignCountries...)
		return ScopeGlobalCountry, combined
	}

	// Rule 2: ASEAN priority routing.
	if intent.ASEANRequested {
		var aseanSpecified []string
		for _, c := range intent.Countries {
			if IsASEANMember(c) {
				aseanSpecified = append(aseanSpecified, c)
			}
		}
		return ScopeASEANCountry, aseanSpecified
	}
	if len(intent.Countries) > 0 && allASEAN(intent.Countries) && hasScopeTable(registry, ScopeASEANCountry, intent.Crop) {
		return ScopeASEANCountry, append([]string(nil), intent.Countries...)
	}

	// Rule 3: Global country scope when countries or global cues exist.
	if len(intent.Countries) > 0 || intent.GlobalCue {
		return ScopeGlobalCountry, append([]string(nil), intent.Countries...)
	}

	// Fallback: pick highest-priority scope available for the crop.
	for _, sc := range []TableScope{ScopeGlobalCountry, ScopeChinaProvince, ScopeASEANCountry, ScopeCropTrade} {
		if hasScopeTable(registry, sc, intent.Crop) {
			return sc, nil
		}
	}
	return ScopeGlobalCountry, nil
}

func allASEAN(countries []string) bool {
	if len(countries) == 0 {
		return false
	}
	for _, c := range countries {
		if !IsASEANMember(c) {
			return false
		}
	}
	return true
}

func hasTradeMetric(metrics []MetricKind) bool {
	for _, m := range metrics {
		if m == MetricExport || m == MetricImport {
			return true
		}
	}
	return false
}

func hasScopeTable(registry *Registry, scope TableScope, crop string) bool {
	for _, tbl := range registry.Tables() {
		if tbl.Scope == scope && tbl.SupportsCrop(crop) {
			return true
		}
	}
	return false
}

func registrySupportsIntent(registry *Registry, intent *ParsedIntent) bool {
	if len(intent.CrossScopeCountries) > 0 {
		if !hasScopeTable(registry, ScopeChinaProvince, intent.Crop) {
			return false
		}
		if allASEAN(intent.CrossScopeCountries) && hasScopeTable(registry, ScopeASEANCountry, intent.Crop) {
			return true
		}
		return hasScopeTable(registry, ScopeGlobalCountry, intent.Crop)
	}
	if hasScopeTable(registry, intent.Scope, intent.Crop) {
		return true
	}
	// ASEAN queries can cleanly fall back to a global_country table filtered to ASEAN members.
	if intent.Scope == ScopeASEANCountry && hasScopeTable(registry, ScopeGlobalCountry, intent.Crop) {
		return true
	}
	return false
}

func matchAndMaskPattern(scratch, pattern string) (bool, string) {
	if isASCIIWord(pattern) {
		if !containsASCIIWord(scratch, pattern) {
			return false, scratch
		}
		return true, maskASCIIWord(scratch, pattern)
	}
	if !strings.Contains(scratch, pattern) {
		return false, scratch
	}
	return true, strings.ReplaceAll(scratch, pattern, " ")
}

func maskASCIIWord(s, word string) string {
	buf := []byte(s)
	start := 0
	for {
		idx := strings.Index(string(buf[start:]), word)
		if idx < 0 {
			break
		}
		pos := start + idx
		end := pos + len(word)
		if hasASCIIWordBoundary(string(buf), pos, end) {
			for i := pos; i < end; i++ {
				buf[i] = ' '
			}
		}
		start = end
	}
	return string(buf)
}

func extractTargetUnits(lower string, target map[MetricKind]Unit) {
	scratch := lower

	// Step A: Compound yield units FIRST (longest patterns first) and mask them.
	yieldPatterns := []struct {
		pattern string
		unit    Unit
	}{
		{"千克每公顷", UnitKgPerHa},
		{"公斤每公顷", UnitKgPerHa},
		{"千克/公顷", UnitKgPerHa},
		{"公斤/公顷", UnitKgPerHa},
		{"kg/ha", UnitKgPerHa},
		{"吨每公顷", UnitTonPerHa},
		{"吨/公顷", UnitTonPerHa},
		{"ton/ha", UnitTonPerHa},
		{"t/ha", UnitTonPerHa},
		{"千克每亩", UnitKgPerMu},
		{"公斤每亩", UnitKgPerMu},
		{"千克/亩", UnitKgPerMu},
		{"公斤/亩", UnitKgPerMu},
		{"kg/mu", UnitKgPerMu},
		{"吨每亩", UnitTonPerMu},
		{"吨/亩", UnitTonPerMu},
		{"ton/mu", UnitTonPerMu},
		{"t/mu", UnitTonPerMu},
	}
	for _, yp := range yieldPatterns {
		if matched, next := matchAndMaskPattern(scratch, yp.pattern); matched {
			if _, exists := target[MetricYield]; !exists {
				target[MetricYield] = yp.unit
			}
			scratch = next
		}
	}

	// Step B: Area units (longest first) and mask them.
	areaPatterns := []struct {
		pattern string
		unit    Unit
	}{
		{"万公顷", Unit10kHa},
		{"10k_ha", Unit10kHa},
		{"千公顷", UnitKHa},
		{"kha", UnitKHa},
		{"公顷", UnitHa},
		{"hectares", UnitHa},
		{"hectare", UnitHa},
		{"万亩", Unit10kMu},
		{"10k_mu", Unit10kMu},
	}
	for _, ap := range areaPatterns {
		if matched, next := matchAndMaskPattern(scratch, ap.pattern); matched {
			if _, exists := target[MetricArea]; !exists {
				target[MetricArea] = ap.unit
			}
			scratch = next
		}
	}
	// Check bare "ha" / "mu" / "亩" carefully (avoid matching "亩产" as area unit "亩").
	scratchNoMuChan := strings.ReplaceAll(scratch, "亩产", " ")
	if _, exists := target[MetricArea]; !exists {
		if strings.Contains(scratchNoMuChan, "亩") || containsASCIIWord(scratchNoMuChan, "mu") {
			target[MetricArea] = UnitMu
		} else if containsASCIIWord(scratchNoMuChan, "ha") {
			target[MetricArea] = UnitHa
		}
	}

	// Step C: Production / mass units (longest first).
	massPatterns := []struct {
		pattern string
		unit    Unit
	}{
		{"百万吨", UnitMT},
		{"10k_ton", Unit10kTon},
		{"万吨", Unit10kTon},
		{"千吨", UnitKT},
		{"kt", UnitKT},
		{"mt", UnitMT},
		{"千克", UnitKg},
		{"公斤", UnitKg},
		{"kg", UnitKg},
		{"tons", UnitTon},
		{"ton", UnitTon},
		{"吨", UnitTon},
	}
	for _, mp := range massPatterns {
		if matched, next := matchAndMaskPattern(scratch, mp.pattern); matched {
			if _, exists := target[MetricProduction]; !exists {
				target[MetricProduction] = mp.unit
			}
			scratch = next
		}
	}
}

func containsASCIIWord(s, word string) bool {
	start := 0
	for {
		idx := strings.Index(s[start:], word)
		if idx < 0 {
			return false
		}
		pos := start + idx
		end := pos + len(word)
		if hasASCIIWordBoundary(s, pos, end) {
			return true
		}
		start = end
	}
}

func containsTerm(s string, terms ...string) bool {
	for _, term := range terms {
		if isASCIIWord(term) {
			if containsASCIIWord(s, term) {
				return true
			}
		} else if strings.Contains(s, term) {
			return true
		}
	}
	return false
}

func isMacroStatisticalAreaUnit(u Unit) bool {
	return u == Unit10kMu || u == Unit10kHa || u == UnitKHa
}

func isMacroStatisticalMassUnit(u Unit) bool {
	return u == Unit10kTon || u == UnitMT || u == UnitKT
}

func hasNonStatisticalAgronomyCue(lower string) bool {
	return containsTerm(lower,
		"施氮", "施磷", "施钾", "施肥", "追肥", "基肥", "氮肥", "磷肥", "钾肥", "化肥",
		"农药", "药剂", "除草剂", "杀虫剂", "杀菌剂", "喷施", "播种量", "用种量", "灌水", "灌溉量",
		"赤腐病", "黑穗病", "宿根矮化", "花叶病", "抗性", "抗病", "感病", "病原", "防治",
		"基因", "转录组", "启动子", "克隆", "测序",
	)
}

func extractMetrics(lower string, targetUnits map[MetricKind]Unit) ([]MetricKind, bool) {
	var metrics []MetricKind
	add := func(m MetricKind) {
		for _, cur := range metrics {
			if cur == m {
				return
			}
		}
		metrics = append(metrics, m)
	}

	if containsTerm(lower, "产量", "总产", "总产量", "产糖量", "食糖产量", "年产量", "production", "output", "outputs") {
		add(MetricProduction)
	}
	if containsTerm(lower, "面积", "种植面积", "播种面积", "收获面积", "植蔗面积", "耕地面积", "area", "areas") {
		add(MetricArea)
	}
	if containsTerm(lower, "单产", "亩产", "单位面积产量", "公顷单产", "平均亩产", "公顷产量", "yield", "yields") {
		add(MetricYield)
	}
	if containsTerm(lower, "出口量", "出口额", "出口", "export", "exports") {
		add(MetricExport)
	}
	if containsTerm(lower, "进口量", "进口额", "进口", "import", "imports") {
		add(MetricImport)
	}

	explicitBenchmark := containsTerm(lower, "目标单产", "基准单产", "单产基准", "target yield", "yield benchmark")
	contextualBenchmark := len(metrics) > 0 && containsTerm(lower, "基准值", "达标", "benchmark")
	benchmark := explicitBenchmark || contextualBenchmark
	if benchmark {
		add(MetricTargetYield)
		if len(metrics) == 1 {
			add(MetricYield)
		}
	}

	// Only infer a metric from macro statistical yearbook units (万吨/万亩/千公顷/etc.)
	// when no explicit metric was named and no agronomic cultivation/pathology cue is present.
	// Micro units (kg, 公顷, 亩, kg/ha) never synthesize statistical metrics on their own.
	if len(metrics) == 0 && !hasNonStatisticalAgronomyCue(lower) {
		if u, ok := targetUnits[MetricArea]; ok && isMacroStatisticalAreaUnit(u) {
			add(MetricArea)
		}
		if u, ok := targetUnits[MetricProduction]; ok && isMacroStatisticalMassUnit(u) && len(metrics) == 0 {
			add(MetricProduction)
		}
	}

	return metrics, benchmark
}

func extractYears(lower string, intent *ParsedIntent) {
	scratch := lower
	if m := yearBetweenRe.FindStringSubmatchIndex(scratch); m != nil {
		y1, _ := strconv.Atoi(scratch[m[2]:m[3]])
		y2, _ := strconv.Atoi(scratch[m[4]:m[5]])
		if y1 > y2 {
			y1, y2 = y2, y1
		}
		intent.YearStart = y1
		intent.YearEnd = y2
		intent.UseBetween = true
		scratch = scratch[:m[0]] + strings.Repeat(" ", m[1]-m[0]) + scratch[m[1]:]
		return
	}

	if m := recentYearsRe.FindStringSubmatch(scratch); m != nil {
		rawN := m[1]
		if rawN == "" {
			rawN = m[2]
		}
		if n := parseFlexibleNumber(rawN); n > 0 {
			intent.RecentYears = n
			intent.UseBetween = true
		}
		return
	}

	runs := digitRunRe.FindAllString(scratch, -1)
	seen := map[int]bool{}
	var years []int
	for _, run := range runs {
		if len(run) != 4 {
			continue
		}
		y, err := strconv.Atoi(run)
		if err != nil || y < 1900 || y > 2099 {
			continue
		}
		if !seen[y] {
			seen[y] = true
			years = append(years, y)
		}
	}
	sort.Ints(years)
	switch len(years) {
	case 1:
		intent.YearStart = years[0]
		intent.YearEnd = years[0]
	case 0:
		// Leave unset; planner resolves against table coverage.
	default:
		intent.Years = years
	}
}

func classifyOperationAndLimit(lower string, intent *ParsedIntent) {
	// Detect sort direction.
	if containsAny(lower, "最低", "最小", "最少", "倒数", "从低到高", "升序", "lowest", "minimum", "bottom") {
		intent.SortAsc = true
	}

	// Parse explicit LIMIT from Top-N patterns.
	explicitN := 0
	if m := extTopNRe.FindStringSubmatch(lower); m != nil {
		explicitN = parseFlexibleNumber(m[1])
	} else if m := topNRe.FindStringSubmatch(lower); m != nil {
		explicitN = parseFlexibleNumber(m[1])
	}
	if explicitN > 0 {
		if explicitN > 100 {
			explicitN = 100
		}
		intent.Limit = explicitN
		intent.ExplicitLimit = true
	}
	wantAll := containsAny(lower, "全部", "所有", "完整", "all ") || strings.HasSuffix(lower, "all")
	if wantAll && !intent.ExplicitLimit {
		intent.Limit = 100
		intent.ExplicitLimit = true
	}

	hasRankCue := containsAny(lower, "排名", "排行", "榜单", "rank", "ranking") || intent.ExplicitLimit && !wantAll
	hasExtremumCue := containsAny(lower, "最高", "最大", "峰值", "最多", "最低", "最小", "最少", "谷值", "highest", "maximum", "peak", "lowest", "minimum")
	hasTrendCue := containsAny(lower, "趋势", "变化", "历年", "逐年", "走势", "演变", "trend", "over time", "time series")
	hasCompareCue := containsAny(lower, "对比", "比较", "差距", "compare", "versus", " vs ")
	hasSumCue := containsAny(lower, "合计", "总计", "总和", "之和", "累计", "sum", "total of")
	hasAvgCue := containsAny(lower, "平均", "均值", "年均", "average", "mean")

	switch {
	case hasRankCue:
		intent.Operation = OpRank
	case hasExtremumCue:
		intent.Operation = OpExtremum
	case hasSumCue:
		intent.Operation = OpAggregate
		intent.AggFunc = "SUM"
	case hasAvgCue:
		intent.Operation = OpAggregate
		intent.AggFunc = "AVG"
	case hasTrendCue || (intent.UseBetween && len(intent.Regions) > 0 && !hasCompareCue):
		intent.Operation = OpTrend
	case hasCompareCue || len(intent.Regions) >= 2 || len(intent.Years) >= 2:
		intent.Operation = OpCompare
	case len(intent.Regions) == 0 && (intent.ProvinceCue || intent.ASEANRequested || intent.GlobalCue):
		intent.Operation = OpRank
	default:
		intent.Operation = OpLookup
	}

	// Dynamic LIMIT calculation (never arbitrarily truncates ASEAN 10 countries or multi-region comparisons).
	if !intent.ExplicitLimit {
		yearSpan := 1
		if intent.YearEnd > intent.YearStart && intent.YearStart > 0 {
			yearSpan = intent.YearEnd - intent.YearStart + 1
		} else if intent.RecentYears > 0 {
			yearSpan = intent.RecentYears
		} else if len(intent.Years) > 0 {
			yearSpan = len(intent.Years)
		}
		regionCount := len(intent.Regions)
		if regionCount == 0 {
			regionCount = 10
		}

		switch intent.Operation {
		case OpExtremum:
			intent.Limit = 1
		case OpRank:
			if intent.Scope == ScopeASEANCountry {
				intent.Limit = maxInt(10, len(ASEANCanonicalMembers()))
			} else {
				intent.Limit = maxInt(10, len(intent.Regions))
			}
		case OpTrend:
			intent.Limit = clampLimit(regionCount*maxInt(yearSpan, 15), 20, 100)
		case OpCompare:
			intent.Limit = clampLimit(regionCount*yearSpan, 20, 100)
		case OpAggregate:
			intent.Limit = clampLimit(regionCount, 20, 100)
		default:
			intent.Limit = clampLimit(regionCount*yearSpan, 20, 100)
		}
	}
}

func parseFlexibleNumber(raw string) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if n, err := strconv.Atoi(raw); err == nil {
		return n
	}
	digits := map[rune]int{
		'零': 0, '一': 1, '二': 2, '两': 2, '三': 3, '四': 4,
		'五': 5, '六': 6, '七': 7, '八': 8, '九': 9,
	}
	runes := []rune(raw)
	if len(runes) == 1 {
		if runes[0] == '十' {
			return 10
		}
		if d, ok := digits[runes[0]]; ok {
			return d
		}
		return 0
	}
	total := 0
	curr := 0
	for _, r := range runes {
		switch r {
		case '十':
			if curr == 0 {
				curr = 1
			}
			total += curr * 10
			curr = 0
		case '百':
			if curr == 0 {
				curr = 1
			}
			total += curr * 100
			curr = 0
		default:
			if d, ok := digits[r]; ok {
				curr = d
			}
		}
	}
	return total + curr
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func nonEmptyOrFallback(primary, fallback []string) []string {
	if len(primary) > 0 {
		return append([]string(nil), primary...)
	}
	return append([]string(nil), fallback...)
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func clampLimit(v, minV, maxV int) int {
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}
