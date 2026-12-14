package agristats

import (
	"strings"
	"testing"
)

func conflictFixture(t *testing.T) *Registry {
	t.Helper()
	r := NewRegistry()
	err := r.RegisterTable(TableSpec{
		Name: "fao_global_sugarcane", Scope: ScopeGlobalCountry,
		InlineCSV: "country,year,crop,area_kha,production_10k_ton,yield_kg_per_ha\n巴西,2021,sugarcane,100,500,48000\n巴西,2023,sugarcane,110,550,50000\n",
		YearMin:   2010, YearMax: 2023, DefaultCrops: []string{"sugarcane"},
		Dimensions: DimensionColumns{Country: "country", Year: "year", Crop: "crop"},
		Metrics: map[MetricKind]MetricColumn{
			MetricArea:       {Column: "area_kha", Unit: UnitKHa},
			MetricProduction: {Column: "production_10k_ton", Unit: Unit10kTon},
			MetricYield:      {Column: "yield_kg_per_ha", Unit: UnitKgPerHa},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestSourceConflictPlans(t *testing.T) {
	r := conflictFixture(t)
	for q, want := range map[string]bool{
		"巴西2021年甘蔗产量是多少？":     true,
		"印度2022年甘蔗收获面积是多少？":   true,
		"2022年全球甘蔗产量排名前五的国家":  true,
		"巴西2020年至2023年甘蔗产量趋势": true,
		"巴西2023年甘蔗产量是多少？":     false,
		"巴西2010年甘蔗收获面积是多少？":   false,
		"中国2022年甘蔗产量是多少？":     false,
		"巴西2022年甘蔗单产是多少？":     false,
	} {
		t.Run(q, func(t *testing.T) {
			i := RouteQuery(r, q)
			if !i.Matched {
				t.Fatal(i.Reason)
			}
			p, err := BuildPlan(r, i)
			if err != nil {
				t.Fatal(err)
			}
			if p.SourceConflict != want || (p.SQL == "") != want || p.OutOfRange {
				t.Fatalf("conflict=%v years=%v %d-%d regions=%v", p.SourceConflict, p.Years, p.YearStart, p.YearEnd, i.Regions)
			}
		})
	}
}

func TestSourceConflictScope(t *testing.T) {
	global := &TableSpec{Name: "fao_global_sugarcane"}
	independent := &TableSpec{Name: "china_asean_sugarcane"}
	owners := map[MetricKind]metricOwner{MetricYield: {DerivedProd: global, DerivedArea: independent}}
	if len(repeatedCaneRegions) != 47 {
		t.Fatal(len(repeatedCaneRegions))
	}
	for _, y := range []int{2021, 2022} {
		p := &QueryPlan{Years: []int{y, 2023}}
		for _, region := range repeatedCaneRegions {
			if !conflictsWithCaneSource(p, owners, []string{"中国", region}) {
				t.Fatal(y, region)
			}
		}
		if conflictsWithCaneSource(p, map[MetricKind]metricOwner{MetricArea: {Table: independent}}, nil) {
			t.Fatal("independent source blocked")
		}
	}
	if conflictsWithCaneSource(&QueryPlan{Years: []int{2020, 2023}}, owners, nil) {
		t.Fatal("discrete years treated as range")
	}
	if !strings.Contains(FormatSummaryMarkdown(&AgriStatsResult{SourceConflict: true}), "待复核") {
		t.Fatal("missing notice")
	}
}
