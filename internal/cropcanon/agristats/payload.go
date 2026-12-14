package agristats

import (
	"fmt"
	"math"
	"strings"
)

// QueryOperation classifies the analytical shape of an agricultural statistics query.
type QueryOperation string

const (
	OpLookup    QueryOperation = "lookup"
	OpRank      QueryOperation = "rank"
	OpCompare   QueryOperation = "compare"
	OpTrend     QueryOperation = "trend"
	OpExtremum  QueryOperation = "extremum"
	OpAggregate QueryOperation = "aggregate"
)

// SourceAttribution records auditable provenance for an agricultural statistics result.
type SourceAttribution struct {
	Tables            []string `json:"tables"`
	DisplayNames      []string `json:"display_names,omitempty"`
	Sources           []string `json:"sources,omitempty"`
	YearMin           int      `json:"year_min,omitempty"`
	YearMax           int      `json:"year_max,omitempty"`
	RequestedYearSpan string   `json:"requested_year_span,omitempty"`
	CoverageNote      string   `json:"coverage_note,omitempty"`
	UnitPolicy        string   `json:"unit_policy,omitempty"`
}

// DisplayTitle formats a concise human-readable provenance title.
func (s SourceAttribution) DisplayTitle() string {
	if len(s.DisplayNames) > 0 {
		return strings.Join(s.DisplayNames, " + ")
	}
	if len(s.Tables) > 0 {
		return strings.Join(s.Tables, " + ")
	}
	return "CropCanon 农业统计引擎"
}

// ResultColumn describes one column in AgriStatsResult.Rows.
type ResultColumn struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Unit  string `json:"unit,omitempty"`
	Type  string `json:"type"` // string | integer | number
}

// UnitConversionRecord audits a deterministic unit conversion or derived metric computation.
type UnitConversionRecord struct {
	Metric   MetricKind `json:"metric"`
	FromUnit string     `json:"from_unit"`
	ToUnit   string     `json:"to_unit"`
	Formula  string     `json:"formula"`
}

// ChartSeries describes one numeric series in ChartSpec.
type ChartSeries struct {
	Name  string `json:"name"`
	Field string `json:"field"`
	Unit  string `json:"unit,omitempty"`
	Type  string `json:"type"` // bar | line
}

// ChartSpec is a renderer-neutral structured chart specification for frontend
// visualization (bar, ranked_bar, grouped_bar, line, or table).
type ChartSpec struct {
	ChartType string            `json:"chart_type"`
	Title     string            `json:"title"`
	Subtitle  string            `json:"subtitle,omitempty"`
	XField    string            `json:"x_field"`
	YFields   []string          `json:"y_fields"`
	Unit      string            `json:"unit,omitempty"`
	Units     map[string]string `json:"units,omitempty"`
	Series    []ChartSeries     `json:"series"`
	Data      []map[string]any  `json:"data"`
}

// AgriStatsResult is the structured, auditable payload returned by the
// deterministic DuckDB agricultural statistics engine for SSE, API, Agent tools,
// and MCP responses.
type AgriStatsResult struct {
	Query           string                 `json:"query"`
	Matched         bool                   `json:"matched"`
	OutOfRange      bool                   `json:"out_of_range,omitempty"`
	SourceConflict  bool                   `json:"source_conflict,omitempty"`
	Scope           TableScope             `json:"scope,omitempty"`
	Operation       QueryOperation         `json:"operation,omitempty"`
	Crop            string                 `json:"crop,omitempty"`
	TablesUsed      []string               `json:"tables_used,omitempty"`
	JoinPath        []string               `json:"join_path,omitempty"`
	SQL             string                 `json:"sql,omitempty"`
	Source          SourceAttribution      `json:"source,omitempty"`
	Columns         []ResultColumn         `json:"columns,omitempty"`
	Rows            []map[string]any       `json:"rows,omitempty"`
	RowCount        int                    `json:"row_count"`
	Units           map[string]string      `json:"units,omitempty"`
	UnitConversions []UnitConversionRecord `json:"unit_conversions,omitempty"`
	SummaryMarkdown string                 `json:"summary_markdown,omitempty"`
	ChartSpec       *ChartSpec             `json:"chart_spec,omitempty"`
}

// BuildChartSpec builds a frontend-ready ChartSpec from the executed query plan and rows.
func BuildChartSpec(plan *QueryPlan, columns []ResultColumn, rows []map[string]any) *ChartSpec {
	if plan == nil || len(rows) == 0 {
		return nil
	}

	xField := ""
	var yFields []string
	units := make(map[string]string)
	var series []ChartSeries

	// Decide x-axis field based on operation.
	hasYear := false
	hasRegion := false
	for _, col := range columns {
		if col.Key == "year" {
			hasYear = true
		}
		if col.Key == "region" || col.Key == "province" || col.Key == "country" {
			hasRegion = true
			if xField == "" {
				xField = col.Key
			}
		}
	}
	if plan.Intent.Operation == OpTrend && hasYear {
		xField = "year"
	} else if xField == "" && hasYear {
		xField = "year"
	} else if xField == "" && len(columns) > 0 {
		xField = columns[0].Key
	}

	chartType := "table"
	seriesType := "bar"
	switch plan.Intent.Operation {
	case OpRank:
		chartType = "ranked_bar"
		seriesType = "bar"
	case OpTrend:
		chartType = "line"
		seriesType = "line"
	case OpCompare:
		if len(plan.MetricSelects) > 1 {
			chartType = "grouped_bar"
		} else {
			chartType = "bar"
		}
		seriesType = "bar"
	case OpExtremum:
		if len(rows) > 1 {
			chartType = "bar"
		} else if hasYear && !hasRegion {
			chartType = "bar"
		} else {
			chartType = "table"
		}
		seriesType = "bar"
	case OpLookup, OpAggregate:
		if len(rows) > 1 {
			chartType = "bar"
		} else {
			chartType = "table"
		}
		seriesType = "bar"
	}

	primaryUnit := ""
	for _, col := range columns {
		if col.Type == "number" {
			yFields = append(yFields, col.Key)
			if col.Unit != "" {
				units[col.Key] = col.Unit
				if primaryUnit == "" {
					primaryUnit = col.Unit
				}
			}
			series = append(series, ChartSeries{
				Name:  col.Label,
				Field: col.Key,
				Unit:  col.Unit,
				Type:  seriesType,
			})
		}
	}

	title := buildChartTitle(plan)
	subtitle := ""
	if plan.Source.RequestedYearSpan != "" {
		subtitle = fmt.Sprintf("口径: %s | 年份: %s", plan.Source.DisplayTitle(), plan.Source.RequestedYearSpan)
	} else {
		subtitle = fmt.Sprintf("口径: %s", plan.Source.DisplayTitle())
	}

	return &ChartSpec{
		ChartType: chartType,
		Title:     title,
		Subtitle:  subtitle,
		XField:    xField,
		YFields:   yFields,
		Unit:      primaryUnit,
		Units:     units,
		Series:    series,
		Data:      rows,
	}
}

func buildChartTitle(plan *QueryPlan) string {
	var parts []string
	if plan.Source.RequestedYearSpan != "" {
		parts = append(parts, plan.Source.RequestedYearSpan)
	}
	if plan.Intent.Crop != "" {
		parts = append(parts, cropDisplayZH(plan.Intent.Crop))
	}
	var mLabels []string
	for _, ms := range plan.MetricSelects {
		mLabels = append(mLabels, ms.Label)
	}
	if len(mLabels) > 0 {
		parts = append(parts, strings.Join(mLabels, "与"))
	}
	switch plan.Intent.Operation {
	case OpRank:
		parts = append(parts, "排名")
	case OpTrend:
		parts = append(parts, "变化趋势")
	case OpCompare:
		parts = append(parts, "对比")
	case OpExtremum:
		if plan.Intent.SortAsc {
			parts = append(parts, "最低值")
		} else {
			parts = append(parts, "最高值")
		}
	}
	if len(parts) == 0 {
		return "农业统计查询结果"
	}
	return strings.Join(parts, " ")
}

// FormatSummaryMarkdown generates a deterministic, zero-hallucination Markdown
// answer block containing exact queried rows, unit conversion notes, provenance,
// and auditable SQL.
func FormatSummaryMarkdown(res *AgriStatsResult) string {
	if res == nil {
		return ""
	}
	var b strings.Builder

	if res.SourceConflict {
		return "本次查询涉及 2021–2022 年全球甘蔗统计表中待复核的总产量或收获面积。原表跨年重复，部分数值与单产不符，暂不提供相关数值、排名或推算结果。可改查 2023 年或使用独立来源。"
	}
	if res.OutOfRange {
		b.WriteString("### 农业统计查询结果（年份超出数据覆盖范围）\n\n")
		if res.Source.CoverageNote != "" {
			b.WriteString(res.Source.CoverageNote + "\n\n")
		} else {
			b.WriteString(fmt.Sprintf("请求年份区间 `%s` 超出当前统计表覆盖范围（%d–%d）。\n\n",
				res.Source.RequestedYearSpan, res.Source.YearMin, res.Source.YearMax))
		}
		b.WriteString(fmt.Sprintf("- **数据来源**：%s\n", res.Source.DisplayTitle()))
		if res.Source.YearMin > 0 && res.Source.YearMax > 0 {
			b.WriteString(fmt.Sprintf("- **表覆盖年份**：%d–%d\n", res.Source.YearMin, res.Source.YearMax))
		}
		return b.String()
	}

	b.WriteString("### 农业统计确定性查询结果（DuckDB）\n\n")
	if res.Source.CoverageNote != "" {
		b.WriteString("> 口径提示：" + res.Source.CoverageNote + "\n\n")
	}

	if len(res.Rows) == 0 {
		b.WriteString("在当前已注册农业统计表中未检索到符合条件的记录。\n\n")
	} else {
		// Markdown table header.
		headers := make([]string, len(res.Columns))
		seps := make([]string, len(res.Columns))
		for i, col := range res.Columns {
			if col.Unit != "" {
				headers[i] = fmt.Sprintf("%s (%s)", col.Label, col.Unit)
			} else {
				headers[i] = col.Label
			}
			if col.Type == "number" || col.Type == "integer" {
				seps[i] = "---:"
			} else {
				seps[i] = "---"
			}
		}
		b.WriteString("| " + strings.Join(headers, " | ") + " |\n")
		b.WriteString("| " + strings.Join(seps, " | ") + " |\n")
		for _, row := range res.Rows {
			vals := make([]string, len(res.Columns))
			for i, col := range res.Columns {
				vals[i] = formatCellValue(row[col.Key], col.Type)
			}
			b.WriteString("| " + strings.Join(vals, " | ") + " |\n")
		}
		b.WriteString("\n")
	}

	if len(res.UnitConversions) > 0 {
		b.WriteString("**单位换算与派生口径**：\n")
		for _, uc := range res.UnitConversions {
			b.WriteString(fmt.Sprintf("- `%s`: %s -> %s（`%s`）\n", uc.Metric, uc.FromUnit, uc.ToUnit, uc.Formula))
		}
		b.WriteString("\n")
	}

	b.WriteString("**数据出处与审计信息**：\n")
	b.WriteString(fmt.Sprintf("- **来源表**：`%s`（%s）\n", strings.Join(res.TablesUsed, "`, `"), res.Source.DisplayTitle()))
	if len(res.Source.Sources) > 0 {
		b.WriteString(fmt.Sprintf("- **统计出处**：%s\n", strings.Join(res.Source.Sources, "；")))
	}
	if len(res.JoinPath) > 0 {
		b.WriteString(fmt.Sprintf("- **多表关联路径**：%s\n", strings.Join(res.JoinPath, " → ")))
	}
	if res.Source.YearMin > 0 && res.Source.YearMax > 0 {
		b.WriteString(fmt.Sprintf("- **数据年份覆盖**：%d–%d", res.Source.YearMin, res.Source.YearMax))
		if res.Source.RequestedYearSpan != "" {
			b.WriteString(fmt.Sprintf("（本次查询：%s）", res.Source.RequestedYearSpan))
		}
		b.WriteString("\n")
	}
	if res.SQL != "" {
		b.WriteString("\n```sql\n" + res.SQL + "\n```\n")
	}
	return b.String()
}

func formatCellValue(v any, colType string) string {
	if v == nil {
		return "N/A"
	}
	switch n := v.(type) {
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return "N/A"
		}
		if math.Abs(n-math.Round(n)) < 1e-9 && colType == "integer" {
			return fmt.Sprintf("%.0f", n)
		}
		// Trim trailing zeros cleanly while preserving up to 4 decimals of precision.
		s := fmt.Sprintf("%.4f", n)
		s = strings.TrimRight(s, "0")
		s = strings.TrimRight(s, ".")
		return s
	case int64:
		return fmt.Sprintf("%d", n)
	case int:
		return fmt.Sprintf("%d", n)
	default:
		return fmt.Sprintf("%v", v)
	}
}

func cropDisplayZH(canonical string) string {
	switch canonical {
	case "sugarcane":
		return "甘蔗"
	case "sugarbeet":
		return "甜菜"
	case "sugar_crops":
		return "糖料"
	case "rice":
		return "水稻"
	case "wheat":
		return "小麦"
	case "maize":
		return "玉米"
	case "soybean":
		return "大豆"
	case "cassava":
		return "木薯"
	case "cotton":
		return "棉花"
	case "rapeseed":
		return "油菜"
	case "peanut":
		return "花生"
	case "tea":
		return "茶叶"
	default:
		return canonical
	}
}
