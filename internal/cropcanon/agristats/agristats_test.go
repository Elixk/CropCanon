package agristats

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func almostEqual(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

func asFloat(t *testing.T, row map[string]any, key string) float64 {
	t.Helper()
	raw, ok := row[key]
	if !ok {
		t.Fatalf("missing key %q in row %+v", key, row)
	}
	switch v := raw.(type) {
	case float64:
		return v
	case int64:
		return float64(v)
	case int:
		return float64(v)
	default:
		t.Fatalf("key %q has non-numeric type %T (%v)", key, raw, raw)
		return 0
	}
}

func asInt64(t *testing.T, row map[string]any, key string) int64 {
	t.Helper()
	raw, ok := row[key]
	if !ok {
		t.Fatalf("missing key %q in row %+v", key, row)
	}
	switch v := raw.(type) {
	case int64:
		return v
	case int:
		return int64(v)
	case float64:
		return int64(v)
	default:
		t.Fatalf("key %q has non-integer type %T (%v)", key, raw, raw)
		return 0
	}
}

// buildStandardStatsRegistry creates a realistic multi-table agricultural
// statistics catalog mirroring FAOSTAT global, China provincial, and ASEAN
// country tables for STATS-01..08 regression tests.
func buildStandardStatsRegistry(t *testing.T) *Registry {
	t.Helper()
	reg := NewRegistry()

	globalCSV := strings.Join([]string{
		"crop,country,region_group,year,production_10k_ton,area_kha,yield_kg_per_ha",
		"sugarcane,巴西,americas,2010,71746.4,9076.7,79044.6",
		"sugarcane,巴西,americas,2015,75029.0,10111.4,74202.4",
		"sugarcane,巴西,americas,2020,75711.7,10042.2,75393.5",
		"sugarcane,巴西,americas,2022,72442.8,9885.6,73281.1",
		"sugarcane,巴西,americas,2023,78259.0,10066.0,77749.0",
		"sugarcane,印度,south_asia,2020,37050.0,4603.0,80491.0",
		"sugarcane,印度,south_asia,2022,43942.5,5175.0,84913.0",
		"sugarcane,印度,south_asia,2023,49053.3,5885.0,83353.1",
		"sugarcane,中国,east_asia,2020,10812.1,1353.0,79912.0",
		"sugarcane,中国,east_asia,2022,10338.1,1300.0,79523.8",
		"sugarcane,中国,east_asia,2023,10456.5,1315.0,79517.1",
		"sugarcane,泰国,asean,2020,7497.0,1650.0,45436.4",
		"sugarcane,泰国,asean,2022,9207.0,1545.0,59592.2",
		"sugarcane,巴基斯坦,south_asia,2020,6638.0,1040.0,63826.9",
		"sugarcane,巴基斯坦,south_asia,2023,8865.1,1319.0,67210.8",
		"sugarcane,墨西哥,americas,2023,5510.2,795.0,69310.7",
		"sugarcane,哥伦比亚,americas,2023,3580.0,415.0,86265.1",
		"sugarcane,澳大利亚,oceania,2023,3240.0,360.0,90000.0",
	}, "\n") + "\n"

	chinaProvCSV := strings.Join([]string{
		"crop,province,year,production_10k_ton,area_10k_mu,yield_t_per_ha",
		"sugarcane,广西,2018,7410.0,1150.0,96.6522",
		"sugarcane,广西,2019,7320.0,1140.0,96.3158",
		"sugarcane,广西,2020,7500.0,1155.0,97.4026",
		"sugarcane,广西,2021,7180.0,1130.0,95.3097",
		"sugarcane,广西,2022,7050.0,1110.0,95.2703",
		"sugarcane,广西,2023,7200.0,1125.0,75.0",
		"sugarcane,云南,2023,1680.0,300.0,66.0",
		"sugarcane,广东,2023,1150.0,195.0,72.0",
		"sugarcane,海南,2023,210.0,42.0,60.0",
		"sugarcane,福建,2023,95.0,18.0,63.0",
		"sugarcane,四川,2023,58.0,12.0,58.0",
		"sugarcane,湖南,2023,42.0,9.0,56.0",
		"sugarcane,江西,2023,35.0,7.5,54.0",
		"sugarcane,贵州,2023,28.0,6.0,52.0",
		"sugarcane,浙江,2023,22.0,4.5,55.0",
	}, "\n") + "\n"

	aseanCSV := strings.Join([]string{
		"crop,country,year,production_10k_ton,area_kha,yield_t_per_ha",
		"sugarcane,泰国,2022,9207.0,1545.0,59.5922",
		"sugarcane,印度尼西亚,2022,3630.0,490.0,74.0816",
		"sugarcane,菲律宾,2022,2346.0,398.0,58.9447",
		"sugarcane,越南,2022,1108.0,170.0,65.1765",
		"sugarcane,缅甸,2022,1025.0,165.0,62.1212",
		"sugarcane,老挝,2022,245.0,38.0,64.4737",
		"sugarcane,柬埔寨,2022,115.0,22.0,52.2727",
		"sugarcane,马来西亚,2022,32.0,6.0,53.3333",
	}, "\n") + "\n"

	if err := reg.RegisterTable(TableSpec{
		Name:         "global_sugarcane_stats",
		DisplayName:  "FAOSTAT 全球主要国家甘蔗统计表",
		Scope:        ScopeGlobalCountry,
		SourceName:   "FAOSTAT Crops & Livestock (2010-2023)",
		SourceFormat: SourceFormatInlineCSV,
		InlineCSV:    globalCSV,
		YearMin:      2010,
		YearMax:      2023,
		DefaultCrops: []string{"sugarcane"},
		Dimensions: DimensionColumns{
			Crop:        "crop",
			Country:     "country",
			RegionGroup: "region_group",
			Year:        "year",
		},
		Metrics: map[MetricKind]MetricColumn{
			MetricProduction: {Column: "production_10k_ton", Unit: Unit10kTon, Label: "产量"},
			MetricArea:       {Column: "area_kha", Unit: UnitKHa, Label: "收获面积"},
			MetricYield:      {Column: "yield_kg_per_ha", Unit: UnitKgPerHa, Label: "单产"},
		},
		Priority: 10,
	}); err != nil {
		t.Fatalf("register global table: %v", err)
	}

	if err := reg.RegisterTable(TableSpec{
		Name:         "china_province_sugarcane_stats",
		DisplayName:  "中国分省甘蔗统计年鉴表",
		Scope:        ScopeChinaProvince,
		SourceName:   "中国农村统计年鉴 (2018-2023)",
		SourceFormat: SourceFormatInlineCSV,
		InlineCSV:    chinaProvCSV,
		YearMin:      2018,
		YearMax:      2023,
		DefaultCrops: []string{"sugarcane"},
		Dimensions: DimensionColumns{
			Crop:     "crop",
			Province: "province",
			Year:     "year",
		},
		Metrics: map[MetricKind]MetricColumn{
			MetricProduction: {Column: "production_10k_ton", Unit: Unit10kTon, Label: "产量"},
			MetricArea:       {Column: "area_10k_mu", Unit: Unit10kMu, Label: "种植面积"},
			MetricYield:      {Column: "yield_t_per_ha", Unit: UnitTonPerHa, Label: "单产"},
		},
		Priority: 20,
	}); err != nil {
		t.Fatalf("register china province table: %v", err)
	}

	if err := reg.RegisterTable(TableSpec{
		Name:         "asean_sugarcane_stats",
		DisplayName:  "东盟各国甘蔗专项统计表",
		Scope:        ScopeASEANCountry,
		SourceName:   "ASEAN Food Security Information System & FAOSTAT (2022)",
		SourceFormat: SourceFormatInlineCSV,
		InlineCSV:    aseanCSV,
		YearMin:      2022,
		YearMax:      2022,
		DefaultCrops: []string{"sugarcane"},
		Dimensions: DimensionColumns{
			Crop:    "crop",
			Country: "country",
			Year:    "year",
		},
		Metrics: map[MetricKind]MetricColumn{
			MetricProduction: {Column: "production_10k_ton", Unit: Unit10kTon, Label: "产量"},
			MetricArea:       {Column: "area_kha", Unit: UnitKHa, Label: "种植面积"},
			MetricYield:      {Column: "yield_t_per_ha", Unit: UnitTonPerHa, Label: "单产"},
		},
		Priority: 30,
	}); err != nil {
		t.Fatalf("register asean table: %v", err)
	}

	return reg
}

func TestUnitConversionsExactRational(t *testing.T) {
	// 15 万亩 == 10,000 ha exactly (1 ha = 15 mu)
	ha, err := ConvertUnit(15.0, Unit10kMu, UnitHa)
	if err != nil || !almostEqual(ha, 10000.0, 1e-9) {
		t.Fatalf("15 万亩 -> ha = %v (err=%v), want 10000", ha, err)
	}
	// 1125 万亩 == 750,000 ha exactly
	ha2, err := ConvertUnit(1125.0, Unit10kMu, UnitHa)
	if err != nil || !almostEqual(ha2, 750000.0, 1e-9) {
		t.Fatalf("1125 万亩 -> ha = %v (err=%v), want 750000", ha2, err)
	}
	// 1 万吨 == 10,000 t == 10 kt
	tons, err := ConvertUnit(78259.0, Unit10kTon, UnitTon)
	if err != nil || !almostEqual(tons, 782590000.0, 1e-6) {
		t.Fatalf("78259 万吨 -> ton = %v (err=%v)", tons, err)
	}
	kt, err := ConvertUnit(7200.0, Unit10kTon, UnitKT)
	if err != nil || !almostEqual(kt, 72000.0, 1e-9) {
		t.Fatalf("7200 万吨 -> kt = %v (err=%v)", kt, err)
	}
	// 75 t/ha == 5000 kg/mu exactly (1 kg/mu = 0.015 t/ha)
	kgMu, err := ConvertUnit(75.0, UnitTonPerHa, UnitKgPerMu)
	if err != nil || !almostEqual(kgMu, 5000.0, 1e-9) {
		t.Fatalf("75 t/ha -> kg/mu = %v (err=%v), want 5000", kgMu, err)
	}
	// Round-trip 5000 kg/mu == 75 t/ha
	tHa, err := ConvertUnit(5000.0, UnitKgPerMu, UnitTonPerHa)
	if err != nil || !almostEqual(tHa, 75.0, 1e-9) {
		t.Fatalf("5000 kg/mu -> t/ha = %v (err=%v), want 75", tHa, err)
	}
	// Incompatible dimensions rejected
	if _, err := ConvertUnit(10.0, Unit10kTon, UnitHa); err == nil {
		t.Fatal("expected error converting mass to area")
	}
}

func TestStats01To08RegressionSuiteRealDuckDB(t *testing.T) {
	reg := buildStandardStatsRegistry(t)
	eng, err := NewEngine(reg)
	if err != nil {
		t.Fatalf("new engine: %v", err)
	}
	defer func() { _ = eng.Close() }()
	ctx := context.Background()

	t.Run("STATS-01_Brazil_2023_PointLookup_ExactValues", func(t *testing.T) {
		res, err := eng.Query(ctx, "巴西2023年甘蔗产量、收获面积和单产分别是多少？")
		if err != nil {
			t.Fatalf("query error: %v", err)
		}
		if !res.Matched || res.RowCount != 1 {
			t.Fatalf("expected 1 matched row, got matched=%v count=%d sql=%s", res.Matched, res.RowCount, res.SQL)
		}
		if res.Scope != ScopeGlobalCountry {
			t.Fatalf("scope = %s, want %s", res.Scope, ScopeGlobalCountry)
		}
		row := res.Rows[0]
		if !almostEqual(asFloat(t, row, "production"), 78259.0, 1e-6) {
			t.Fatalf("production = %v, want 78259.0", row["production"])
		}
		if !almostEqual(asFloat(t, row, "area"), 10066.0, 1e-6) {
			t.Fatalf("area = %v, want 10066.0", row["area"])
		}
		if !almostEqual(asFloat(t, row, "yield"), 77749.0, 1e-6) {
			t.Fatalf("yield = %v, want 77749.0", row["yield"])
		}
		if res.SQL == "" || len(res.Source.Sources) == 0 || res.ChartSpec == nil {
			t.Fatalf("missing audit fields: sql=%q sources=%v chart=%v", res.SQL, res.Source.Sources, res.ChartSpec)
		}
	})

	t.Run("STATS-02_CompoundAlias_ChinaIndiaBrazil_2020_Compare", func(t *testing.T) {
		res, err := eng.Query(ctx, "2020年中印巴甘蔗产量对比")
		if err != nil {
			t.Fatalf("query error: %v", err)
		}
		if !res.Matched || res.RowCount != 3 {
			t.Fatalf("expected 3 rows, got matched=%v count=%d sql=%s", res.Matched, res.RowCount, res.SQL)
		}
		wantOrder := []struct {
			country string
			prod    float64
		}{
			{"巴西", 75711.7},
			{"印度", 37050.0},
			{"中国", 10812.1},
		}
		for i, w := range wantOrder {
			if res.Rows[i]["country"] != w.country {
				t.Fatalf("row[%d] country = %v, want %s", i, res.Rows[i]["country"], w.country)
			}
			if !almostEqual(asFloat(t, res.Rows[i], "production"), w.prod, 1e-6) {
				t.Fatalf("row[%d] production = %v, want %v", i, res.Rows[i]["production"], w.prod)
			}
		}
		if res.ChartSpec == nil || res.ChartSpec.ChartType != "bar" {
			t.Fatalf("expected bar chart spec, got %+v", res.ChartSpec)
		}
	})

	t.Run("STATS-03_BetweenYearRange_ExtremumGuard", func(t *testing.T) {
		res, err := eng.Query(ctx, "2010-2022年巴西甘蔗产量最高是哪一年？")
		if err != nil {
			t.Fatalf("query error: %v", err)
		}
		if !res.Matched || res.RowCount != 1 {
			t.Fatalf("expected 1 extremum row, got matched=%v count=%d sql=%s", res.Matched, res.RowCount, res.SQL)
		}
		if !strings.Contains(res.SQL, "BETWEEN 2010 AND 2022") {
			t.Fatalf("SQL must use BETWEEN 2010 AND 2022, got: %s", res.SQL)
		}
		if gotYear := asInt64(t, res.Rows[0], "year"); gotYear != 2020 {
			t.Fatalf("peak year in 2010-2022 = %d, want 2020 (must not leak 2023)", gotYear)
		}
		if !almostEqual(asFloat(t, res.Rows[0], "production"), 75711.7, 1e-6) {
			t.Fatalf("peak production = %v, want 75711.7", res.Rows[0]["production"])
		}
	})

	t.Run("STATS-04_ProvinceOverridesCountryAlias", func(t *testing.T) {
		// Mentions BOTH "中国" and Chinese provinces -> MUST route to china_province!
		res, err := eng.Query(ctx, "2023年中国广西、云南、广东、海南甘蔗产量排名")
		if err != nil {
			t.Fatalf("query error: %v", err)
		}
		if !res.Matched || res.Scope != ScopeChinaProvince {
			t.Fatalf("expected ScopeChinaProvince, got matched=%v scope=%s sql=%s", res.Matched, res.Scope, res.SQL)
		}
		if res.RowCount != 4 {
			t.Fatalf("expected 4 provinces, got %d (%+v)", res.RowCount, res.Rows)
		}
		wantProvs := []struct {
			prov string
			prod float64
		}{
			{"广西", 7200.0},
			{"云南", 1680.0},
			{"广东", 1150.0},
			{"海南", 210.0},
		}
		for i, w := range wantProvs {
			if res.Rows[i]["province"] != w.prov || !almostEqual(asFloat(t, res.Rows[i], "production"), w.prod, 1e-6) {
				t.Fatalf("row[%d] = %+v, want %s/%v", i, res.Rows[i], w.prov, w.prod)
			}
		}
		if res.ChartSpec == nil || res.ChartSpec.ChartType != "ranked_bar" {
			t.Fatalf("expected ranked_bar chart, got %+v", res.ChartSpec)
		}
	})

	t.Run("STATS-05_DynamicLimit_Top8AndDefault10", func(t *testing.T) {
		// Explicit Top 8 on national provincial ranking ("全国各省" overrides "全国"!)
		res8, err := eng.Query(ctx, "2023年全国各省甘蔗种植面积前8名")
		if err != nil {
			t.Fatalf("query error: %v", err)
		}
		if !res8.Matched || res8.Scope != ScopeChinaProvince || res8.RowCount != 8 {
			t.Fatalf("top 8 provincial: matched=%v scope=%s count=%d sql=%s", res8.Matched, res8.Scope, res8.RowCount, res8.SQL)
		}
		if !strings.Contains(res8.SQL, "LIMIT 8") {
			t.Fatalf("expected LIMIT 8 in SQL: %s", res8.SQL)
		}
		if res8.Rows[0]["province"] != "广西" || res8.Rows[7]["province"] != "江西" {
			t.Fatalf("unexpected ranking bounds: first=%v eighth=%v", res8.Rows[0], res8.Rows[7])
		}

		// Default ranking without explicit N returns 10 rows (no hardcoded LIMIT 5 truncation!)
		resAll, err := eng.Query(ctx, "2023年中国分省甘蔗产量排名")
		if err != nil {
			t.Fatalf("query error: %v", err)
		}
		if !resAll.Matched || resAll.RowCount != 10 {
			t.Fatalf("default provincial rank: matched=%v count=%d sql=%s", resAll.Matched, resAll.RowCount, resAll.SQL)
		}
	})

	t.Run("STATS-06_ASEANPriorityAndNoSubstringCollision", func(t *testing.T) {
		res, err := eng.Query(ctx, "2022年东盟各国甘蔗产量排名")
		if err != nil {
			t.Fatalf("query error: %v", err)
		}
		if !res.Matched || res.Scope != ScopeASEANCountry {
			t.Fatalf("expected ScopeASEANCountry, got matched=%v scope=%s", res.Matched, res.Scope)
		}
		if len(res.TablesUsed) != 1 || res.TablesUsed[0] != "asean_sugarcane_stats" {
			t.Fatalf("expected asean_sugarcane_stats priority, got tables=%v", res.TablesUsed)
		}
		// Must return all 8 ASEAN countries in fixture (never truncated at LIMIT 5!).
		if res.RowCount != 8 {
			t.Fatalf("expected 8 ASEAN rows, got %d (sql=%s)", res.RowCount, res.SQL)
		}
		if res.Rows[0]["country"] != "泰国" || res.Rows[1]["country"] != "印度尼西亚" || res.Rows[7]["country"] != "马来西亚" {
			t.Fatalf("unexpected ASEAN ranking: %+v", res.Rows)
		}

		// Explicit ASEAN member subset including "印度尼西亚" must NOT falsely include "印度"!
		sub, err := eng.Query(ctx, "2022年泰国、印度尼西亚、越南、菲律宾甘蔗产量对比")
		if err != nil {
			t.Fatalf("sub query error: %v", err)
		}
		if !sub.Matched || sub.Scope != ScopeASEANCountry || sub.RowCount != 4 {
			t.Fatalf("ASEAN subset failed: matched=%v scope=%s count=%d sql=%s", sub.Matched, sub.Scope, sub.RowCount, sub.SQL)
		}
		for _, r := range sub.Rows {
			if r["country"] == "印度" {
				t.Fatalf("印度尼西亚 falsely matched 印度: %+v", sub.Rows)
			}
		}
	})

	t.Run("STATS-07_MultiYearBetweenTrendAndLineChart", func(t *testing.T) {
		res, err := eng.Query(ctx, "2018至2023年广西甘蔗产量变化趋势")
		if err != nil {
			t.Fatalf("query error: %v", err)
		}
		if !res.Matched || res.Operation != OpTrend || res.RowCount != 6 {
			t.Fatalf("trend query: matched=%v op=%s count=%d sql=%s", res.Matched, res.Operation, res.RowCount, res.SQL)
		}
		if !strings.Contains(res.SQL, "BETWEEN 2018 AND 2023") {
			t.Fatalf("trend SQL missing BETWEEN 2018 AND 2023: %s", res.SQL)
		}
		wantYears := []int64{2018, 2019, 2020, 2021, 2022, 2023}
		wantProds := []float64{7410.0, 7320.0, 7500.0, 7180.0, 7050.0, 7200.0}
		for i := range wantYears {
			if asInt64(t, res.Rows[i], "year") != wantYears[i] || !almostEqual(asFloat(t, res.Rows[i], "production"), wantProds[i], 1e-6) {
				t.Fatalf("row[%d] = %+v, want year=%d prod=%v", i, res.Rows[i], wantYears[i], wantProds[i])
			}
		}
		if res.ChartSpec == nil || res.ChartSpec.ChartType != "line" || res.ChartSpec.XField != "year" {
			t.Fatalf("expected line chart on year, got %+v", res.ChartSpec)
		}
	})

	t.Run("STATS-08_CrossUnitConversionExactness", func(t *testing.T) {
		res, err := eng.Query(ctx, "2023年广西、云南甘蔗种植面积换算为公顷，单产换算为公斤/亩，产量换算为千吨")
		if err != nil {
			t.Fatalf("query error: %v", err)
		}
		if !res.Matched || res.RowCount != 2 {
			t.Fatalf("expected 2 rows, got matched=%v count=%d sql=%s", res.Matched, res.RowCount, res.SQL)
		}
		// 广西: prod 7200 万吨 -> 72000 kt; area 1125 万亩 -> 750000 ha; yield 75 t/ha -> 5000 kg/mu
		gx := res.Rows[0]
		yn := res.Rows[1]
		if gx["province"] != "广西" || yn["province"] != "云南" {
			t.Fatalf("unexpected row order: %+v", res.Rows)
		}
		if !almostEqual(asFloat(t, gx, "production"), 72000.0, 1e-6) {
			t.Fatalf("广西 production(kt) = %v, want 72000.0", gx["production"])
		}
		if !almostEqual(asFloat(t, gx, "area"), 750000.0, 1e-6) {
			t.Fatalf("广西 area(ha) = %v, want 750000.0", gx["area"])
		}
		if !almostEqual(asFloat(t, gx, "yield"), 5000.0, 1e-6) {
			t.Fatalf("广西 yield(kg/mu) = %v, want 5000.0", gx["yield"])
		}
		// 云南: prod 1680 万吨 -> 16800 kt; area 300 万亩 -> 200000 ha; yield 66 t/ha -> 4400 kg/mu
		if !almostEqual(asFloat(t, yn, "production"), 16800.0, 1e-6) ||
			!almostEqual(asFloat(t, yn, "area"), 200000.0, 1e-6) ||
			!almostEqual(asFloat(t, yn, "yield"), 4400.0, 1e-6) {
			t.Fatalf("云南 converted values mismatch: %+v", yn)
		}
		if len(res.UnitConversions) != 3 {
			t.Fatalf("expected 3 audited unit conversions, got %+v", res.UnitConversions)
		}
	})
}

func TestMultiTableJoinDerivedYieldAndBenchmark(t *testing.T) {
	reg := NewRegistry()

	prodCSV := strings.Join([]string{
		"crop,province,year,prod_10k_ton",
		"sugarcane,广西,2023,7200.0",
		"sugarcane,云南,2023,1800.0",
		"sugarcane,广东,2023,1200.0",
	}, "\n") + "\n"

	areaCSV := strings.Join([]string{
		"crop,province,year,area_10k_mu",
		"sugarcane,广西,2023,1125.0",
		"sugarcane,云南,2023,300.0",
		"sugarcane,广东,2023,250.0",
	}, "\n") + "\n"

	benchmarkCSV := strings.Join([]string{
		"crop,target_yield_t_per_ha",
		"sugarcane,85.0",
	}, "\n") + "\n"

	if err := reg.RegisterTable(TableSpec{
		Name:         "china_prov_production",
		DisplayName:  "中国分省甘蔗产量表",
		Scope:        ScopeChinaProvince,
		SourceName:   "分省产量统计库 (2023)",
		SourceFormat: SourceFormatInlineCSV,
		InlineCSV:    prodCSV,
		YearMin:      2023,
		YearMax:      2023,
		DefaultCrops: []string{"sugarcane"},
		Dimensions:   DimensionColumns{Crop: "crop", Province: "province", Year: "year"},
		Metrics: map[MetricKind]MetricColumn{
			MetricProduction: {Column: "prod_10k_ton", Unit: Unit10kTon, Label: "产量"},
		},
		Priority: 20,
	}); err != nil {
		t.Fatal(err)
	}

	if err := reg.RegisterTable(TableSpec{
		Name:         "china_prov_area",
		DisplayName:  "中国分省甘蔗面积表",
		Scope:        ScopeChinaProvince,
		SourceName:   "分省面积统计库 (2023)",
		SourceFormat: SourceFormatInlineCSV,
		InlineCSV:    areaCSV,
		YearMin:      2023,
		YearMax:      2023,
		DefaultCrops: []string{"sugarcane"},
		Dimensions:   DimensionColumns{Crop: "crop", Province: "province", Year: "year"},
		Metrics: map[MetricKind]MetricColumn{
			MetricArea: {Column: "area_10k_mu", Unit: Unit10kMu, Label: "种植面积"},
		},
		Priority: 15,
	}); err != nil {
		t.Fatal(err)
	}

	if err := reg.RegisterTable(TableSpec{
		Name:         "crop_benchmarks",
		DisplayName:  "作物单产基准参考表",
		Scope:        ScopeCropBenchmark,
		SourceName:   "国家糖料产业发展规划基准",
		SourceFormat: SourceFormatInlineCSV,
		InlineCSV:    benchmarkCSV,
		DefaultCrops: []string{"sugarcane"},
		Dimensions:   DimensionColumns{Crop: "crop"},
		Metrics: map[MetricKind]MetricColumn{
			MetricTargetYield: {Column: "target_yield_t_per_ha", Unit: UnitTonPerHa, Label: "目标单产"},
		},
		Priority: 5,
	}); err != nil {
		t.Fatal(err)
	}

	if err := reg.RegisterJoinEdge(JoinEdge{
		LeftTable:  "china_prov_production",
		RightTable: "china_prov_area",
		JoinType:   "INNER",
		Keys: []JoinKeyPair{
			{LeftColumn: "crop", RightColumn: "crop"},
			{LeftColumn: "province", RightColumn: "province"},
			{LeftColumn: "year", RightColumn: "year"},
		},
		Description: "join province production and area on (crop, province, year)",
	}); err != nil {
		t.Fatal(err)
	}

	if err := reg.RegisterJoinEdge(JoinEdge{
		LeftTable:  "china_prov_production",
		RightTable: "crop_benchmarks",
		JoinType:   "LEFT",
		Keys:       []JoinKeyPair{{LeftColumn: "crop", RightColumn: "crop"}},
		Description: "join crop benchmark target yield on crop",
	}); err != nil {
		t.Fatal(err)
	}

	eng, err := NewEngine(reg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Close() }()
	ctx := context.Background()

	// 1. Derived yield in t/ha across joined production (10k_ton) + area (10k_mu) tables:
	//    广西: 7200 / 1125 * 15 = 96.0 t/ha
	//    云南: 1800 / 300 * 15  = 90.0 t/ha
	//    广东: 1200 / 250 * 15  = 72.0 t/ha
	resTHa, err := eng.Query(ctx, "2023年广西、云南、广东甘蔗单产（吨/公顷）排名")
	if err != nil {
		t.Fatalf("derived yield t/ha error: %v", err)
	}
	if !resTHa.Matched || resTHa.RowCount != 3 || len(resTHa.TablesUsed) != 2 || len(resTHa.JoinPath) != 1 {
		t.Fatalf("expected 2-table join with 3 rows, got matched=%v count=%d tables=%v join=%v sql=%s",
			resTHa.Matched, resTHa.RowCount, resTHa.TablesUsed, resTHa.JoinPath, resTHa.SQL)
	}
	if !strings.Contains(resTHa.SQL, `INNER JOIN "china_prov_area"`) {
		t.Fatalf("expected INNER JOIN in SQL: %s", resTHa.SQL)
	}
	wantTHa := []struct {
		prov string
		y    float64
	}{
		{"广西", 96.0},
		{"云南", 90.0},
		{"广东", 72.0},
	}
	for i, w := range wantTHa {
		if resTHa.Rows[i]["province"] != w.prov || !almostEqual(asFloat(t, resTHa.Rows[i], "yield"), w.y, 1e-6) {
			t.Fatalf("row[%d] = %+v, want %s/%v", i, resTHa.Rows[i], w.prov, w.y)
		}
	}

	// 2. Derived yield in kg/mu across joined tables:
	//    广西: 7200 / 1125 * 1000 = 6400.0 kg/mu
	//    云南: 1800 / 300 * 1000  = 6000.0 kg/mu
	resKgMu, err := eng.Query(ctx, "2023年广西、云南甘蔗单产（公斤/亩）对比")
	if err != nil {
		t.Fatalf("derived yield kg/mu error: %v", err)
	}
	if !resKgMu.Matched || resKgMu.RowCount != 2 {
		t.Fatalf("expected 2 rows, got %+v", resKgMu)
	}
	if !almostEqual(asFloat(t, resKgMu.Rows[0], "yield"), 6400.0, 1e-6) ||
		!almostEqual(asFloat(t, resKgMu.Rows[1], "yield"), 6000.0, 1e-6) {
		t.Fatalf("derived kg/mu mismatch: %+v", resKgMu.Rows)
	}

	// 3. 3-table Join: production + area (derived yield) + benchmark target_yield!
	resBench, err := eng.Query(ctx, "2023年广西、云南甘蔗单产与目标单产对比")
	if err != nil {
		t.Fatalf("3-table benchmark join error: %v", err)
	}
	if !resBench.Matched || len(resBench.TablesUsed) != 3 || resBench.RowCount != 2 {
		t.Fatalf("expected 3-table join with 2 rows, got matched=%v tables=%v count=%d sql=%s",
			resBench.Matched, resBench.TablesUsed, resBench.RowCount, resBench.SQL)
	}
	if !almostEqual(asFloat(t, resBench.Rows[0], "target_yield"), 85.0, 1e-6) {
		t.Fatalf("expected target_yield 85.0, got %+v", resBench.Rows[0])
	}
}

func TestYearCoverageGuardAndOutOfRange(t *testing.T) {
	reg := buildStandardStatsRegistry(t)
	eng, err := NewEngine(reg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Close() }()
	ctx := context.Background()

	// Completely out-of-range year must return OutOfRange=true with 0 rows and explicit coverage notice.
	res, err := eng.Query(ctx, "2035年巴西甘蔗产量是多少")
	if err != nil {
		t.Fatalf("out-of-range query returned unexpected error: %v", err)
	}
	if !res.Matched || !res.OutOfRange || res.RowCount != 0 {
		t.Fatalf("expected OutOfRange=true with 0 rows, got %+v", res)
	}
	if !strings.Contains(res.SummaryMarkdown, "2010–2023") {
		t.Fatalf("out-of-range summary must disclose table coverage 2010–2023: %s", res.SummaryMarkdown)
	}

	// Partially overlapping BETWEEN range clamps safely and discloses CoverageNote.
	clamped, err := eng.Query(ctx, "2005-2022年巴西甘蔗产量最高是哪一年")
	if err != nil {
		t.Fatalf("clamped query error: %v", err)
	}
	if !clamped.Matched || clamped.OutOfRange || clamped.RowCount != 1 {
		t.Fatalf("expected 1 clamped row, got %+v", clamped)
	}
	if !strings.Contains(clamped.SQL, "BETWEEN 2010 AND 2022") {
		t.Fatalf("expected clamped BETWEEN 2010 AND 2022, got %s", clamped.SQL)
	}
	if clamped.Source.CoverageNote == "" {
		t.Fatal("expected CoverageNote explaining year clamp")
	}
}

func TestNonCanonicalAndAdHocQueriesReturnUnmatchedForFallback(t *testing.T) {
	reg := buildStandardStatsRegistry(t)
	eng, err := NewEngine(reg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Close() }()
	ctx := context.Background()

	fallbackQueries := []string{
		"count rows",
		"分析上传的 exp_trial.csv 的各组糖度均值",
		"统计这个文件 lab_data.xlsx 的总行数",
		"甘蔗赤腐病的病原菌特征与防治方法是什么？",
		"2023年黑龙江大豆产量是多少？", // soybean not registered in sugarcane-only catalog
		"hello",
	}
	for _, q := range fallbackQueries {
		res, err := eng.Query(ctx, q)
		if err != nil {
			t.Fatalf("query %q returned error: %v", q, err)
		}
		if res.Matched {
			t.Fatalf("query %q must return Matched=false for lossless fallback, got matched scope=%s sql=%s",
				q, res.Scope, res.SQL)
		}
	}
}

func TestValidateReadOnlySQLBlocksInjection(t *testing.T) {
	allowed := []string{"global_sugarcane_stats"}
	badQueries := []string{
		`DROP TABLE global_sugarcane_stats`,
		`SELECT * FROM global_sugarcane_stats; DROP TABLE global_sugarcane_stats`,
		`SELECT * FROM global_sugarcane_stats -- comment`,
		`SELECT * FROM read_csv_auto('/etc/passwd')`,
		`SELECT * FROM unregistered_secret_table`,
		`COPY global_sugarcane_stats TO '/tmp/out.csv'`,
	}
	for _, q := range badQueries {
		if err := ValidateReadOnlySQL(q, allowed); err == nil {
			t.Fatalf("expected ValidateReadOnlySQL to reject %q", q)
		}
	}
	good := `SELECT t0."country" FROM "global_sugarcane_stats" AS t0 WHERE LOWER(CAST(t0."country" AS VARCHAR)) = '巴西' LIMIT 10`
	if err := ValidateReadOnlySQL(good, allowed); err != nil {
		t.Fatalf("expected valid SELECT to pass, got %v", err)
	}
}

func TestLoadCatalogFromDirAndEnv(t *testing.T) {
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "prov.csv")
	csvData := "crop,province,year,production_10k_ton\nsugarcane,广西,2023,7200.0\nsugarcane,云南,2023,1680.0\n"
	if err := os.WriteFile(csvPath, []byte(csvData), 0o600); err != nil {
		t.Fatal(err)
	}
	manifest := CatalogManifest{
		Tables: []TableSpec{{
			Name:         "disk_prov_stats",
			DisplayName:  "磁盘分省甘蔗表",
			Scope:        ScopeChinaProvince,
			SourceName:   "本地测试目录",
			SourceFormat: SourceFormatCSV,
			FilePath:     "prov.csv",
			YearMin:      2023,
			YearMax:      2023,
			DefaultCrops: []string{"sugarcane"},
			Dimensions:   DimensionColumns{Crop: "crop", Province: "province", Year: "year"},
			Metrics: map[MetricKind]MetricColumn{
				MetricProduction: {Column: "production_10k_ton", Unit: Unit10kTon, Label: "产量"},
			},
		}},
	}
	raw, _ := json.Marshal(manifest)
	if err := os.WriteFile(filepath.Join(dir, "catalog.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv(EnvCatalogDir, dir)
	eng, err := LoadEngineFromEnv()
	if err != nil || eng == nil {
		t.Fatalf("LoadEngineFromEnv failed: eng=%v err=%v", eng, err)
	}
	defer func() { _ = eng.Close() }()

	res, err := eng.Query(context.Background(), "2023年广西甘蔗产量")
	if err != nil || !res.Matched || res.RowCount != 1 {
		t.Fatalf("disk catalog query failed: res=%+v err=%v", res, err)
	}
	if !almostEqual(asFloat(t, res.Rows[0], "production"), 7200.0, 1e-6) {
		t.Fatalf("production = %v, want 7200.0", res.Rows[0]["production"])
	}
}

func TestEdgeCases_ASEANFallback_EnglishCSV_RecentYears_Aggregate_TwoHopJoin(t *testing.T) {
	ctx := context.Background()

	// 1. ASEAN fallback when only global_country table exists (with English country names + region_group)
	reg := NewRegistry()
	enGlobalCSV := strings.Join([]string{
		"crop,country,region_group,year,production_10k_ton",
		"sugarcane,Thailand,asean,2021,6618.0",
		"sugarcane,Thailand,asean,2022,9207.0",
		"sugarcane,Thailand,asean,2023,9388.0",
		"sugarcane,Indonesia,asean,2023,3630.0",
		"sugarcane,Brazil,americas,2023,78259.0",
	}, "\n") + "\n"
	if err := reg.RegisterTable(TableSpec{
		Name:         "en_global_stats",
		DisplayName:  "FAOSTAT English Global Table",
		Scope:        ScopeGlobalCountry,
		SourceName:   "FAOSTAT",
		SourceFormat: SourceFormatInlineCSV,
		InlineCSV:    enGlobalCSV,
		YearMin:      2021,
		YearMax:      2023,
		DefaultCrops: []string{"sugarcane"},
		Dimensions:   DimensionColumns{Crop: "crop", Country: "country", RegionGroup: "region_group", Year: "year"},
		Metrics:      map[MetricKind]MetricColumn{MetricProduction: {Column: "production_10k_ton", Unit: Unit10kTon, Label: "产量"}},
	}); err != nil {
		t.Fatal(err)
	}
	eng, err := NewEngine(reg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Close() }()

	// Chinese ASEAN query falls back to region_group='asean' on global table and excludes Brazil!
	aseanRes, err := eng.Query(ctx, "2023年东盟各国甘蔗产量排名")
	if err != nil || !aseanRes.Matched || aseanRes.RowCount != 2 {
		t.Fatalf("ASEAN fallback on global table failed: res=%+v err=%v", aseanRes, err)
	}
	if aseanRes.Rows[0]["country"] != "Thailand" || aseanRes.Rows[1]["country"] != "Indonesia" {
		t.Fatalf("unexpected ASEAN fallback rows: %+v", aseanRes.Rows)
	}

	// Chinese region alias ("巴西") matches English CSV value ("Brazil")!
	cnToEn, err := eng.Query(ctx, "2023年巴西甘蔗产量")
	if err != nil || !cnToEn.Matched || cnToEn.RowCount != 1 || !almostEqual(asFloat(t, cnToEn.Rows[0], "production"), 78259.0, 1e-6) {
		t.Fatalf("Chinese-to-English region alias match failed: res=%+v err=%v", cnToEn, err)
	}

	// Relative recent 3 years ("近3年") emits BETWEEN 2021 AND 2023
	recent, err := eng.Query(ctx, "近3年泰国甘蔗产量变化趋势")
	if err != nil || !recent.Matched || recent.RowCount != 3 || !strings.Contains(recent.SQL, "BETWEEN 2021 AND 2023") {
		t.Fatalf("recent 3 years query failed: res=%+v err=%v", recent, err)
	}

	// Aggregate SUM across years
	agg, err := eng.Query(ctx, "2021-2023年泰国甘蔗产量合计")
	if err != nil || !agg.Matched || agg.RowCount != 1 {
		t.Fatalf("aggregate SUM query failed: res=%+v err=%v", agg, err)
	}
	if !almostEqual(asFloat(t, agg.Rows[0], "production"), 6618.0+9207.0+9388.0, 1e-6) {
		t.Fatalf("aggregate SUM = %v, want %v", agg.Rows[0]["production"], 6618.0+9207.0+9388.0)
	}

	// 2-hop Join Graph path verification: tableA <-> bridge <-> tableC
	g := NewRegistry()
	for _, name := range []string{"tbl_a", "tbl_bridge", "tbl_c"} {
		if err := g.RegisterTable(TableSpec{
			Name:       name,
			Scope:      ScopeChinaProvince,
			Dimensions: DimensionColumns{Province: "province"},
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := g.RegisterJoinEdge(JoinEdge{
		LeftTable: "tbl_a", RightTable: "tbl_bridge",
		Keys: []JoinKeyPair{{LeftColumn: "province", RightColumn: "province"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := g.RegisterJoinEdge(JoinEdge{
		LeftTable: "tbl_bridge", RightTable: "tbl_c",
		Keys: []JoinKeyPair{{LeftColumn: "region_code", RightColumn: "region_code"}},
	}); err != nil {
		t.Fatal(err)
	}
	path, ok := g.FindJoinPath("tbl_a", "tbl_c")
	if !ok || len(path) != 2 || path[0].ToTable != "tbl_bridge" || path[1].ToTable != "tbl_c" {
		t.Fatalf("2-hop join path mismatch: ok=%v path=%+v", ok, path)
	}
}

func TestTradeExportAndImportQueriesAndExportDatabaseRejection(t *testing.T) {
	reg := NewRegistry()
	tradeCSV := strings.Join([]string{
		"crop,country,year,export_kt,import_kt",
		"sugarcane,巴西,2023,28500.0,12.0",
		"sugarcane,泰国,2023,7600.0,45.0",
		"sugarcane,中国,2023,180.0,4950.0",
	}, "\n") + "\n"
	if err := reg.RegisterTable(TableSpec{
		Name:         "sugarcane_trade_stats",
		DisplayName:  "全球食糖与甘蔗贸易统计表",
		Scope:        ScopeCropTrade,
		SourceName:   "UN Comtrade & FAOSTAT Trade (2023)",
		SourceFormat: SourceFormatInlineCSV,
		InlineCSV:    tradeCSV,
		YearMin:      2023,
		YearMax:      2023,
		DefaultCrops: []string{"sugarcane"},
		Dimensions:   DimensionColumns{Crop: "crop", Country: "country", Year: "year"},
		Metrics: map[MetricKind]MetricColumn{
			MetricExport: {Column: "export_kt", Unit: UnitKT, Label: "出口量"},
			MetricImport: {Column: "import_kt", Unit: UnitKT, Label: "进口量"},
		},
		Priority: 25,
	}); err != nil {
		t.Fatal(err)
	}

	eng, err := NewEngine(reg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Close() }()
	ctx := context.Background()

	res, err := eng.Query(ctx, "2023年巴西、泰国、中国甘蔗出口量和进口量对比")
	if err != nil {
		t.Fatalf("trade query error: %v", err)
	}
	if !res.Matched || res.Scope != ScopeCropTrade || res.RowCount != 3 {
		t.Fatalf("expected 3 matched crop_trade rows, got matched=%v scope=%s count=%d sql=%s",
			res.Matched, res.Scope, res.RowCount, res.SQL)
	}
	if !strings.Contains(res.SQL, `AS "export"`) || !strings.Contains(res.SQL, `AS "import"`) {
		t.Fatalf("expected quoted export/import aliases in SQL: %s", res.SQL)
	}
	if !almostEqual(asFloat(t, res.Rows[0], "export"), 28500.0, 1e-6) ||
		!almostEqual(asFloat(t, res.Rows[2], "import"), 4950.0, 1e-6) {
		t.Fatalf("unexpected trade row values: %+v", res.Rows)
	}

	// Double-quoted identifier escaping ("" inside quotes) passes when safe, while
	// raw EXPORT DATABASE / IMPORT DATABASE / DROP / ATTACH are strictly rejected.
	malicious := []string{
		`EXPORT DATABASE '/tmp/pwn'`,
		`IMPORT DATABASE '/tmp/pwn'`,
		`SELECT * FROM "sugarcane_trade_stats"; EXPORT DATABASE '/tmp/pwn'`,
		`SELECT * FROM "sugarcane_trade_stats"; IMPORT DATABASE '/tmp/pwn'`,
		`SELECT * FROM "sugarcane_trade_stats" EXPORT`,
		`SELECT * FROM "sugarcane_trade_stats" IMPORT`,
		`ATTACH '/tmp/evil.db' AS evil`,
		`DROP TABLE "sugarcane_trade_stats"`,
	}
	for _, bad := range malicious {
		if err := ValidateReadOnlySQL(bad, []string{"sugarcane_trade_stats"}); err == nil {
			t.Fatalf("expected malicious SQL %q to be rejected", bad)
		}
	}
}

func TestRoutingPrecisionMultiYearCrossScopeAndCSVResilience(t *testing.T) {
	reg := buildStandardStatsRegistry(t)
	eng, err := NewEngine(reg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Close() }()
	ctx := context.Background()

	// 1. Non-statistical literature & agronomic fertilization queries MUST NOT match.
	nonStatsQueries := []string{
		"对比广西ROC22和桂糖42号的赤腐病抗性差异",
		"对比广西甘蔗ROC22和桂糖42号的赤腐病抗性差异",
		"甘蔗每公顷施氮多少kg？",
		"甘蔗每亩施钾肥多少公斤？",
		"广西甘蔗宿根矮化病变化趋势与防治数据",
		"Sugarcane cultivars in Jharkhand and Khartoum drought tolerance",
	}
	for _, q := range nonStatsQueries {
		res, err := eng.Query(ctx, q)
		if err != nil {
			t.Fatalf("query %q error: %v", q, err)
		}
		if res.Matched {
			t.Fatalf("literature/cultivation query %q hijacked by agristats: scope=%s sql=%s", q, res.Scope, res.SQL)
		}
	}

	// Verify "kha" word-boundary guard directly on unit extraction.
	units := map[MetricKind]Unit{}
	extractTargetUnits("sugarcane in jharkhand and khartoum", units)
	if _, hasArea := units[MetricArea]; hasArea {
		t.Fatalf("Jharkhand/Khartoum must not trigger UnitKHa: %+v", units)
	}
	extractTargetUnits("sugarcane area in kha", units)
	if units[MetricArea] != UnitKHa {
		t.Fatalf("standalone kha must trigger UnitKHa, got %+v", units)
	}

	// 2. Multi-year enumeration ("2020、2022、2023年") captures all 3 years without skipping 2022.
	multiYr, err := eng.Query(ctx, "2020、2022、2023年巴西甘蔗产量对比")
	if err != nil {
		t.Fatalf("multi-year query error: %v", err)
	}
	if !multiYr.Matched || multiYr.RowCount != 3 {
		t.Fatalf("expected 3 rows for 2020/2022/2023, got matched=%v count=%d sql=%s",
			multiYr.Matched, multiYr.RowCount, multiYr.SQL)
	}
	gotYears := map[int64]bool{}
	for _, r := range multiYr.Rows {
		gotYears[asInt64(t, r, "year")] = true
	}
	for _, wy := range []int64{2020, 2022, 2023} {
		if !gotYears[wy] {
			t.Fatalf("missing year %d in multi-year rows: %+v", wy, multiYr.Rows)
		}
	}

	// 3. Mixed Chinese province + foreign country comparison ("广西和泰国甘蔗产量对比")
	// preserves BOTH 广西 and 泰国 instead of silently dropping 泰国.
	mixed, err := eng.Query(ctx, "广西和泰国甘蔗产量对比")
	if err != nil {
		t.Fatalf("mixed province+country query error: %v", err)
	}
	if !mixed.Matched || mixed.RowCount != 2 {
		t.Fatalf("expected 2 rows (广西 + 泰国), got matched=%v count=%d sql=%s",
			mixed.Matched, mixed.RowCount, mixed.SQL)
	}
	seenRegions := map[string]float64{}
	for _, r := range mixed.Rows {
		regName, _ := r["region"].(string)
		seenRegions[regName] = asFloat(t, r, "production")
	}
	if !almostEqual(seenRegions["泰国"], 9207.0, 1e-6) || !almostEqual(seenRegions["广西"], 7050.0, 1e-6) {
		t.Fatalf("expected both 泰国(9207.0) and 广西(7050.0), got %+v", seenRegions)
	}

	// When only a provincial table exists (no country table), mixed comparison refuses truncation cleanly.
	provOnlyReg := NewRegistry()
	provTbl, _ := reg.Table("china_province_sugarcane_stats")
	if err := provOnlyReg.RegisterTable(*provTbl); err != nil {
		t.Fatal(err)
	}
	provOnlyEng, err := NewEngine(provOnlyReg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = provOnlyEng.Close() }()
	unmatchedMixed, err := provOnlyEng.Query(ctx, "广西和泰国甘蔗产量对比")
	if err != nil || unmatchedMixed.Matched {
		t.Fatalf("provincial-only registry must not silently drop 泰国: res=%+v err=%v", unmatchedMixed, err)
	}

	// 4. CSV resilience with "N/A" and "-" yearbook cells under all_varchar=true + TRY_CAST.
	dirtyReg := NewRegistry()
	dirtyCSV := strings.Join([]string{
		"crop,province,year,production_10k_ton,area_10k_mu",
		"sugarcane,广西,2023,7200.0,1125.0",
		"sugarcane,云南,2023,N/A,-",
		"sugarcane,广东,2023,1200.0,0",
	}, "\n") + "\n"
	if err := dirtyReg.RegisterTable(TableSpec{
		Name:         "dirty_yearbook_stats",
		DisplayName:  "含缺失符统计年鉴表",
		Scope:        ScopeChinaProvince,
		SourceName:   "年鉴缺失值测试",
		SourceFormat: SourceFormatInlineCSV,
		InlineCSV:    dirtyCSV,
		YearMin:      2023,
		YearMax:      2023,
		DefaultCrops: []string{"sugarcane"},
		Dimensions:   DimensionColumns{Crop: "crop", Province: "province", Year: "year"},
		Metrics: map[MetricKind]MetricColumn{
			MetricProduction: {Column: "production_10k_ton", Unit: Unit10kTon, Label: "产量"},
			MetricArea:       {Column: "area_10k_mu", Unit: Unit10kMu, Label: "面积"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	dirtyEng, err := NewEngine(dirtyReg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dirtyEng.Close() }()

	dirtyRes, err := dirtyEng.Query(ctx, "2023年中国各省甘蔗产量（千吨）和单产（吨/公顷）排名")
	if err != nil {
		t.Fatalf("dirty yearbook CSV query crashed: %v", err)
	}
	if !dirtyRes.Matched || dirtyRes.RowCount != 3 {
		t.Fatalf("expected 3 rows from dirty CSV, got matched=%v count=%d", dirtyRes.Matched, dirtyRes.RowCount)
	}
	if !almostEqual(asFloat(t, dirtyRes.Rows[0], "production"), 72000.0, 1e-6) ||
		!almostEqual(asFloat(t, dirtyRes.Rows[0], "yield"), 96.0, 1e-6) {
		t.Fatalf("unexpected converted/derived values on valid row: %+v", dirtyRes.Rows[0])
	}
	if dirtyRes.Rows[2]["production"] != nil || dirtyRes.Rows[2]["yield"] != nil {
		t.Fatalf("expected nil for N/A and '-' cells, got %+v", dirtyRes.Rows[2])
	}
}

func TestSugarbeetAndSugarCropsRoutingAndPriority(t *testing.T) {
	ctx := context.Background()
	reg := NewRegistry()

	if err := reg.RegisterTable(TableSpec{
		Name:         "china_provincial_sugarbeet",
		DisplayName:  "中国分省甜菜播种面积",
		Scope:        ScopeChinaProvince,
		SourceName:   "《中国农村统计年鉴》7-10",
		SourceFormat: SourceFormatInlineCSV,
		InlineCSV: strings.Join([]string{
			"crop,province,year,area_kha",
			"sugarbeet,内蒙古,2023,65.9",
			"sugarbeet,新疆,2023,61.6",
			"sugarbeet,河北,2023,11.9",
		}, "\n") + "\n",
		YearMin:      2022,
		YearMax:      2023,
		DefaultCrops: []string{"sugarbeet"},
		Dimensions:   DimensionColumns{Crop: "crop", Province: "province", Year: "year"},
		Metrics:      map[MetricKind]MetricColumn{MetricArea: {Column: "area_kha", Unit: UnitKHa, Label: "播种面积", Decimals: 2}},
		Priority:     10,
	}); err != nil {
		t.Fatal(err)
	}
	if err := reg.RegisterTable(TableSpec{
		Name:         "china_provincial_sugar_crops",
		DisplayName:  "中国分省糖料总计播种面积",
		Scope:        ScopeChinaProvince,
		SourceName:   "《中国农村统计年鉴》7-10",
		SourceFormat: SourceFormatInlineCSV,
		InlineCSV: strings.Join([]string{
			"crop,province,year,area_kha",
			"sugar_crops,广西,2023,848.1",
			"sugar_crops,云南,2023,212.3",
		}, "\n") + "\n",
		YearMin:      2022,
		YearMax:      2023,
		DefaultCrops: []string{"sugar_crops"},
		Dimensions:   DimensionColumns{Crop: "crop", Province: "province", Year: "year"},
		Metrics:      map[MetricKind]MetricColumn{MetricArea: {Column: "area_kha", Unit: UnitKHa, Label: "播种面积", Decimals: 2}},
		Priority:     10,
	}); err != nil {
		t.Fatal(err)
	}

	eng, err := NewEngine(reg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Close() }()

	resBeet, err := eng.Query(ctx, "2023年内蒙古和新疆的甜菜播种面积分别是多少？")
	if err != nil {
		t.Fatalf("sugarbeet query failed: %v", err)
	}
	if !resBeet.Matched || resBeet.Crop != "sugarbeet" || resBeet.RowCount != 2 {
		t.Fatalf("expected matched sugarbeet 2 rows, got matched=%v crop=%s count=%d", resBeet.Matched, resBeet.Crop, resBeet.RowCount)
	}

	resSugar, err := eng.Query(ctx, "2023年广西糖料播种面积是多少？")
	if err != nil {
		t.Fatalf("sugar_crops query failed: %v", err)
	}
	if !resSugar.Matched || resSugar.Crop != "sugar_crops" || resSugar.RowCount != 1 {
		t.Fatalf("expected matched sugar_crops 1 row, got matched=%v crop=%s count=%d", resSugar.Matched, resSugar.Crop, resSugar.RowCount)
	}

	// Ensure "糖料蔗" still resolves to sugarcane (longest-first alias priority)
	intent := RouteQuery(reg, "2023年广西糖料蔗播种面积是多少？")
	if intent.Crop != "sugarcane" {
		t.Fatalf("expected 糖料蔗 to route to sugarcane, got %q", intent.Crop)
	}
}

