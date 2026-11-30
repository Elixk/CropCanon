package agristats

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// MetricSelect describes one projected metric expression in a QueryPlan.
type MetricSelect struct {
	Kind       MetricKind
	Alias      string
	Label      string
	Unit       Unit
	SQLExpr    string
	Derived    bool
	SourceUnit Unit
	Formula    string
}

// QueryPlan is the deterministic, audited SQL execution plan produced by
// BuildPlan for a ParsedIntent over a Registry.
type QueryPlan struct {
	Intent          *ParsedIntent
	AnchorTable     *TableSpec
	TablesUsed      []*TableSpec
	JoinSteps       []JoinStep
	JoinPath        []string
	Columns         []ResultColumn
	MetricSelects   []MetricSelect
	UnitConversions []UnitConversionRecord
	SQL             string // Parameterized DuckDB SQL (? placeholders)
	Args            []any  // Bound parameters matching SQL placeholders
	DisplaySQL      string // Auditable SQL with safely quoted literals
	Source          SourceAttribution
	OutOfRange      bool
	YearStart       int
	YearEnd         int
	Years           []int
}

// BuildPlan resolves tables, computes any required multi-table Join path across
// the Registry's Join Key Graph, enforces the year BETWEEN coverage guard, and
// emits safe parameterized read-only DuckDB SQL.
func BuildPlan(registry *Registry, intent *ParsedIntent) (*QueryPlan, error) {
	if registry == nil || intent == nil || !intent.Matched {
		return nil, errors.New("cannot build plan for unmatched intent")
	}

	candidates := selectCandidateTables(registry, intent)
	if len(candidates) == 0 {
		return nil, fmt.Errorf("no candidate tables for scope=%s crop=%s", intent.Scope, intent.Crop)
	}

	// Pick optimal table(s) to cover all requested metrics (single table if
	// possible, otherwise shortest Join tree via Registry's Join Key Graph).
	anchor, metricOwners, joinSteps, err := resolveTablesAndJoins(registry, candidates, intent)
	if err != nil {
		return nil, err
	}

	// Build alias map: t0 = anchor, t1..tn = joined tables in JoinStep order.
	tableAliases := map[string]string{anchor.Name: "t0"}
	usedTables := []*TableSpec{anchor}
	usedNames := []string{anchor.Name}
	joinPath := make([]string, 0, len(joinSteps))
	for _, st := range joinSteps {
		if _, exists := tableAliases[st.ToTable]; exists {
			continue
		}
		tbl, ok := registry.Table(st.ToTable)
		if !ok {
			return nil, fmt.Errorf("joined table %q not found in registry", st.ToTable)
		}
		alias := fmt.Sprintf("t%d", len(usedTables))
		tableAliases[st.ToTable] = alias
		usedTables = append(usedTables, tbl)
		usedNames = append(usedNames, tbl.Name)
		keyStrs := make([]string, len(st.Keys))
		for i, kp := range st.Keys {
			keyStrs[i] = fmt.Sprintf("%s.%s=%s.%s", st.FromTable, kp.LeftColumn, st.ToTable, kp.RightColumn)
		}
		joinPath = append(joinPath, fmt.Sprintf("%s %s JOIN %s ON (%s)", st.FromTable, st.JoinType, st.ToTable, strings.Join(keyStrs, " AND ")))
	}

	// Compute effective year coverage across all joined tables that have a year dimension.
	effMin, effMax := computeEffectiveYearCoverage(usedTables)
	source := buildSourceAttribution(usedTables, effMin, effMax)

	plan := &QueryPlan{
		Intent:      intent,
		AnchorTable: anchor,
		TablesUsed:  usedTables,
		JoinSteps:   joinSteps,
		JoinPath:    joinPath,
		Source:      source,
	}

	// Resolve and validate requested years against [effMin, effMax].
	if anchor.Dimensions.Year != "" && effMin > 0 && effMax > 0 {
		if outOfRange, note, span, yStart, yEnd, yList := resolveYearWindow(intent, effMin, effMax); outOfRange {
			plan.OutOfRange = true
			plan.Source.RequestedYearSpan = span
			plan.Source.CoverageNote = note
			return plan, nil
		} else {
			plan.YearStart = yStart
			plan.YearEnd = yEnd
			plan.Years = yList
			plan.Source.RequestedYearSpan = span
			plan.Source.CoverageNote = note
		}
	}

	// Build metric projections (including unit conversions & derived multi-table yield).
	metricSelects, conversions, err := buildMetricSelects(registry, tableAliases, metricOwners, intent)
	if err != nil {
		return nil, err
	}
	plan.MetricSelects = metricSelects
	plan.UnitConversions = conversions

	// Assemble unit policy summary for provenance.
	unitNotes := make([]string, 0, len(metricSelects))
	for _, ms := range metricSelects {
		unitNotes = append(unitNotes, fmt.Sprintf("%s=%s", ms.Alias, UnitDisplayLabel(ms.Unit)))
	}
	plan.Source.UnitPolicy = strings.Join(unitNotes, ", ")

	// Build SELECT, FROM, JOIN, WHERE, GROUP BY, ORDER BY, LIMIT.
	if err := assembleSQL(plan, tableAliases); err != nil {
		return nil, err
	}

	// Final read-only safety validation against registered tables only.
	if err := ValidateReadOnlySQL(plan.DisplaySQL, usedNames); err != nil {
		return nil, fmt.Errorf("SQL safety validation failed: %w", err)
	}

	return plan, nil
}

func selectCandidateTables(registry *Registry, intent *ParsedIntent) []*TableSpec {
	var primary, fallback []*TableSpec
	for _, tbl := range registry.Tables() {
		if !tbl.SupportsCrop(intent.Crop) {
			continue
		}
		if tbl.Scope == intent.Scope {
			primary = append(primary, tbl)
		} else if intent.Scope == ScopeASEANCountry && tbl.Scope == ScopeGlobalCountry {
			fallback = append(fallback, tbl)
		}
	}
	candidates := primary
	if len(candidates) == 0 {
		candidates = fallback
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].Priority != candidates[j].Priority {
			return candidates[i].Priority > candidates[j].Priority
		}
		return candidates[i].Name < candidates[j].Name
	})
	return candidates
}

type metricOwner struct {
	Table       *TableSpec
	DerivedProd *TableSpec
	DerivedArea *TableSpec
}

func resolveTablesAndJoins(
	registry *Registry,
	candidates []*TableSpec,
	intent *ParsedIntent,
) (*TableSpec, map[MetricKind]metricOwner, []JoinStep, error) {
	// Helper: check if a single candidate table covers every requested metric
	// (either natively or via intra-table derived yield from production + area).
	for _, cand := range candidates {
		owners := make(map[MetricKind]metricOwner)
		allCovered := true
		for _, m := range intent.Metrics {
			switch {
			case cand.HasMetric(m):
				owners[m] = metricOwner{Table: cand}
			case m == MetricYield && cand.HasMetric(MetricProduction) && cand.HasMetric(MetricArea):
				owners[m] = metricOwner{DerivedProd: cand, DerivedArea: cand}
			default:
				allCovered = false
			}
		}
		if allCovered {
			return cand, owners, nil, nil
		}
	}

	// Multi-table Join resolution over the Registry's Join Key Graph.
	// Choose the best anchor table from candidates (prefer the one covering the
	// first requested metric, or highest priority).
	anchor := candidates[0]
	for _, cand := range candidates {
		if len(intent.Metrics) > 0 && cand.HasMetric(intent.Metrics[0]) {
			anchor = cand
			break
		}
	}

	// Build pool of all tables reachable from anchor (same scope or benchmark/reference tables).
	allTables := registry.Tables()
	findMetricTable := func(kind MetricKind) *TableSpec {
		if anchor.HasMetric(kind) {
			return anchor
		}
		var best *TableSpec
		bestHops := 1 << 20
		for _, tbl := range allTables {
			if !tbl.HasMetric(kind) || !tbl.SupportsCrop(intent.Crop) {
				continue
			}
			// Keep scope aligned unless joining a reference/benchmark table.
			if tbl.Scope != anchor.Scope && tbl.Scope != ScopeCropBenchmark {
				continue
			}
			path, ok := registry.FindJoinPath(anchor.Name, tbl.Name)
			if !ok {
				continue
			}
			if best == nil || len(path) < bestHops || (len(path) == bestHops && tbl.Priority > best.Priority) {
				best = tbl
				bestHops = len(path)
			}
		}
		return best
	}

	owners := make(map[MetricKind]metricOwner)
	requiredTableNames := make([]string, 0)
	seenReq := map[string]bool{anchor.Name: true}
	addReq := func(tbl *TableSpec) {
		if tbl != nil && !seenReq[tbl.Name] {
			seenReq[tbl.Name] = true
			requiredTableNames = append(requiredTableNames, tbl.Name)
		}
	}

	for _, m := range intent.Metrics {
		if t := findMetricTable(m); t != nil {
			owners[m] = metricOwner{Table: t}
			addReq(t)
			continue
		}
		if m == MetricYield {
			prodTbl := findMetricTable(MetricProduction)
			areaTbl := findMetricTable(MetricArea)
			if prodTbl != nil && areaTbl != nil {
				owners[m] = metricOwner{DerivedProd: prodTbl, DerivedArea: areaTbl}
				addReq(prodTbl)
				addReq(areaTbl)
				continue
			}
		}
		return nil, nil, nil, fmt.Errorf("metric %q cannot be resolved across registered tables from anchor %q", m, anchor.Name)
	}

	joinSteps, ok := registry.FindJoinTree(anchor.Name, requiredTableNames)
	if !ok {
		return nil, nil, nil, fmt.Errorf("no join path connecting %s to %v", anchor.Name, requiredTableNames)
	}
	return anchor, owners, joinSteps, nil
}

func computeEffectiveYearCoverage(tables []*TableSpec) (int, int) {
	effMin, effMax := 0, 0
	for _, t := range tables {
		if t.Dimensions.Year == "" || t.YearMin <= 0 || t.YearMax <= 0 {
			continue
		}
		if effMin == 0 || t.YearMin > effMin {
			effMin = t.YearMin
		}
		if effMax == 0 || t.YearMax < effMax {
			effMax = t.YearMax
		}
	}
	return effMin, effMax
}

func buildSourceAttribution(tables []*TableSpec, effMin, effMax int) SourceAttribution {
	src := SourceAttribution{
		YearMin: effMin,
		YearMax: effMax,
	}
	seenSrc := map[string]bool{}
	for _, t := range tables {
		src.Tables = append(src.Tables, t.Name)
		src.DisplayNames = append(src.DisplayNames, t.DisplayName)
		if t.SourceName != "" && !seenSrc[t.SourceName] {
			seenSrc[t.SourceName] = true
			src.Sources = append(src.Sources, t.SourceName)
		}
	}
	return src
}

func resolveYearWindow(intent *ParsedIntent, effMin, effMax int) (outOfRange bool, note string, span string, yStart, yEnd int, yList []int) {
	if intent.RecentYears > 0 {
		start := effMax - intent.RecentYears + 1
		if start < effMin {
			start = effMin
			note = fmt.Sprintf("请求近 %d 年数据，受表覆盖范围（%d–%d）限制，实际查询 %d–%d 年。", intent.RecentYears, effMin, effMax, start, effMax)
		}
		return false, note, fmt.Sprintf("%d-%d", start, effMax), start, effMax, nil
	}

	if len(intent.Years) > 0 {
		var valid []int
		var dropped []int
		for _, y := range intent.Years {
			if y >= effMin && y <= effMax {
				valid = append(valid, y)
			} else {
				dropped = append(dropped, y)
			}
		}
		if len(valid) == 0 {
			reqStr := joinInts(intent.Years, ", ")
			return true, fmt.Sprintf("请求年份（%s）均超出当前统计表覆盖范围（%d–%d）。", reqStr, effMin, effMax), reqStr, 0, 0, nil
		}
		if len(dropped) > 0 {
			note = fmt.Sprintf("部分请求年份（%s）超出表覆盖范围（%d–%d），仅返回覆盖内年份（%s）。",
				joinInts(dropped, ", "), effMin, effMax, joinInts(valid, ", "))
		}
		return false, note, joinInts(valid, ", "), 0, 0, valid
	}

	if intent.YearStart > 0 && intent.YearEnd > 0 {
		if intent.YearEnd < effMin || intent.YearStart > effMax {
			reqSpan := formatYearSpan(intent.YearStart, intent.YearEnd)
			return true, fmt.Sprintf("请求年份区间（%s）超出当前统计表覆盖范围（%d–%d）。", reqSpan, effMin, effMax), reqSpan, 0, 0, nil
		}
		clampedStart, clampedEnd := intent.YearStart, intent.YearEnd
		if clampedStart < effMin {
			clampedStart = effMin
		}
		if clampedEnd > effMax {
			clampedEnd = effMax
		}
		if clampedStart != intent.YearStart || clampedEnd != intent.YearEnd {
			note = fmt.Sprintf("请求年份区间（%d–%d）部分超出表覆盖范围（%d–%d），已收敛至 %d–%d 年。",
				intent.YearStart, intent.YearEnd, effMin, effMax, clampedStart, clampedEnd)
		}
		return false, note, formatYearSpan(clampedStart, clampedEnd), clampedStart, clampedEnd, nil
	}

	// No explicit year requested: trend & single-region extremum span full coverage;
	// ranking / lookup / compare default to latest available year (effMax).
	if intent.Operation == OpTrend || (intent.Operation == OpExtremum && len(intent.Regions) == 1) {
		return false, "", fmt.Sprintf("%d-%d", effMin, effMax), effMin, effMax, nil
	}
	return false, fmt.Sprintf("未指定年份，默认采用表内最新年份 %d 年。", effMax), strconv.Itoa(effMax), effMax, effMax, nil
}

func buildMetricSelects(
	_ *Registry,
	tableAliases map[string]string,
	owners map[MetricKind]metricOwner,
	intent *ParsedIntent,
) ([]MetricSelect, []UnitConversionRecord, error) {
	var selects []MetricSelect
	var conversions []UnitConversionRecord

	for _, kind := range intent.Metrics {
		owner, ok := owners[kind]
		if !ok {
			return nil, nil, fmt.Errorf("missing table owner for metric %q", kind)
		}

		if owner.Table != nil {
			mc := owner.Table.Metrics[kind]
			alias := tableAliases[owner.Table.Name]
			colRef := fmt.Sprintf(`%s."%s"`, alias, mc.Column)
			targetUnit := mc.Unit
			if reqUnit, ok := intent.TargetUnits[kind]; ok && reqUnit != "" {
				if _, okDim := UnitDimensionOf(reqUnit); okDim {
					if _, err := UnitConversionFactor(mc.Unit, reqUnit); err == nil {
						targetUnit = reqUnit
					}
				}
			}
			expr, formula, err := SQLExprConvertUnit(colRef, mc.Unit, targetUnit)
			if err != nil {
				return nil, nil, err
			}
			label := mc.Label
			if label == "" {
				label = defaultMetricLabelZH(kind)
			}
			selects = append(selects, MetricSelect{
				Kind:       kind,
				Alias:      string(kind),
				Label:      label,
				Unit:       targetUnit,
				SQLExpr:    expr,
				SourceUnit: mc.Unit,
				Formula:    formula,
			})
			if targetUnit != mc.Unit {
				conversions = append(conversions, UnitConversionRecord{
					Metric:   kind,
					FromUnit: string(mc.Unit),
					ToUnit:   string(targetUnit),
					Formula:  formula,
				})
			}
			continue
		}

		// Derived yield across production & area columns (potentially across joined tables).
		if kind == MetricYield && owner.DerivedProd != nil && owner.DerivedArea != nil {
			prodMC := owner.DerivedProd.Metrics[MetricProduction]
			areaMC := owner.DerivedArea.Metrics[MetricArea]
			prodRef := fmt.Sprintf(`%s."%s"`, tableAliases[owner.DerivedProd.Name], prodMC.Column)
			areaRef := fmt.Sprintf(`%s."%s"`, tableAliases[owner.DerivedArea.Name], areaMC.Column)
			targetUnit := UnitTonPerHa
			if reqUnit, ok := intent.TargetUnits[MetricYield]; ok && reqUnit != "" {
				targetUnit = reqUnit
			}
			expr, formula, err := SQLExprDerivedYield(prodRef, prodMC.Unit, areaRef, areaMC.Unit, targetUnit)
			if err != nil {
				return nil, nil, err
			}
			selects = append(selects, MetricSelect{
				Kind:       MetricYield,
				Alias:      string(MetricYield),
				Label:      "单产（派生）",
				Unit:       targetUnit,
				SQLExpr:    expr,
				Derived:    true,
				SourceUnit: Unit(fmt.Sprintf("%s/%s", prodMC.Unit, areaMC.Unit)),
				Formula:    formula,
			})
			conversions = append(conversions, UnitConversionRecord{
				Metric:   MetricYield,
				FromUnit: fmt.Sprintf("%s / %s", prodMC.Unit, areaMC.Unit),
				ToUnit:   string(targetUnit),
				Formula:  formula,
			})
		}
	}

	return selects, conversions, nil
}

func assembleSQL(plan *QueryPlan, tableAliases map[string]string) error {
	anchor := plan.AnchorTable
	intent := plan.Intent
	regionCol := anchor.Dimensions.PrimaryRegionColumn()
	yearCol := anchor.Dimensions.Year
	cropCol := anchor.Dimensions.Crop

	var selectExprs []string
	var columns []ResultColumn
	var groupByExprs []string

	regionAlias := "region"
	regionLabel := "地区"
	switch plan.Intent.Scope {
	case ScopeChinaProvince:
		regionAlias = "province"
		regionLabel = "省份"
	case ScopeASEANCountry, ScopeGlobalCountry:
		regionAlias = "country"
		regionLabel = "国家"
	}

	isAgg := intent.Operation == OpAggregate && (intent.AggFunc == "SUM" || intent.AggFunc == "AVG")

	if regionCol != "" {
		selectExprs = append(selectExprs, fmt.Sprintf(`t0."%s" AS "%s"`, regionCol, regionAlias))
		columns = append(columns, ResultColumn{Key: regionAlias, Label: regionLabel, Type: "string"})
		if isAgg {
			groupByExprs = append(groupByExprs, fmt.Sprintf(`t0."%s"`, regionCol))
		}
	}
	if cropCol != "" {
		selectExprs = append(selectExprs, fmt.Sprintf(`t0."%s" AS "crop"`, cropCol))
		columns = append(columns, ResultColumn{Key: "crop", Label: "作物", Type: "string"})
		if isAgg {
			groupByExprs = append(groupByExprs, fmt.Sprintf(`t0."%s"`, cropCol))
		}
	}
	if yearCol != "" && !isAgg {
		selectExprs = append(selectExprs, fmt.Sprintf(`CAST(t0."%s" AS BIGINT) AS "year"`, yearCol))
		columns = append(columns, ResultColumn{Key: "year", Label: "年份", Type: "integer"})
	}

	for _, ms := range plan.MetricSelects {
		expr := ms.SQLExpr
		if isAgg {
			expr = fmt.Sprintf(`%s(%s)`, intent.AggFunc, ms.SQLExpr)
		}
		selectExprs = append(selectExprs, fmt.Sprintf(`%s AS "%s"`, expr, ms.Alias))
		columns = append(columns, ResultColumn{
			Key:   ms.Alias,
			Label: ms.Label,
			Unit:  UnitDisplayLabel(ms.Unit),
			Type:  "number",
		})
	}
	plan.Columns = columns

	// FROM + JOIN clauses.
	var fromBuilder strings.Builder
	fromBuilder.WriteString(fmt.Sprintf(`FROM "%s" AS t0`, anchor.Name))
	for _, st := range plan.JoinSteps {
		fromAlias := tableAliases[st.FromTable]
		toAlias := tableAliases[st.ToTable]
		conds := make([]string, len(st.Keys))
		for i, kp := range st.Keys {
			conds[i] = fmt.Sprintf(`%s."%s" = %s."%s"`, fromAlias, kp.LeftColumn, toAlias, kp.RightColumn)
		}
		fromBuilder.WriteString(fmt.Sprintf(` %s JOIN "%s" AS %s ON %s`, st.JoinType, st.ToTable, toAlias, strings.Join(conds, " AND ")))
	}

	// WHERE clauses (parameterized + audit display copy).
	var whereParam []string
	var whereDisplay []string
	var args []any

	if cropCol != "" && intent.Crop != "" {
		whereParam = append(whereParam, fmt.Sprintf(`LOWER(CAST(t0."%s" AS VARCHAR)) = ?`, cropCol))
		whereDisplay = append(whereDisplay, fmt.Sprintf(`LOWER(CAST(t0."%s" AS VARCHAR)) = '%s'`, cropCol, escapeSQLLiteral(strings.ToLower(intent.Crop))))
		args = append(args, strings.ToLower(intent.Crop))
	}

	// Region filtering (including ASEAN fallback filter when served by global_country table).
	targetRegions := intent.Regions
	if len(targetRegions) == 0 && intent.Scope == ScopeASEANCountry && anchor.Scope == ScopeGlobalCountry {
		if anchor.Dimensions.RegionGroup != "" {
			whereParam = append(whereParam, fmt.Sprintf(`LOWER(CAST(t0."%s" AS VARCHAR)) = ?`, anchor.Dimensions.RegionGroup))
			whereDisplay = append(whereDisplay, fmt.Sprintf(`LOWER(CAST(t0."%s" AS VARCHAR)) = 'asean'`, anchor.Dimensions.RegionGroup))
			args = append(args, "asean")
		} else {
			targetRegions = ASEANCanonicalMembers()
		}
	}
	if regionCol != "" && len(targetRegions) > 0 {
		var expanded []string
		seenAlias := map[string]bool{}
		for _, r := range targetRegions {
			for _, a := range RegionLookupAliases(r) {
				if !seenAlias[a] {
					seenAlias[a] = true
					expanded = append(expanded, a)
				}
			}
		}
		placeholders := make([]string, len(expanded))
		quoted := make([]string, len(expanded))
		for i, val := range expanded {
			placeholders[i] = "?"
			quoted[i] = "'" + escapeSQLLiteral(val) + "'"
			args = append(args, val)
		}
		whereParam = append(whereParam, fmt.Sprintf(`LOWER(CAST(t0."%s" AS VARCHAR)) IN (%s)`, regionCol, strings.Join(placeholders, ", ")))
		whereDisplay = append(whereDisplay, fmt.Sprintf(`LOWER(CAST(t0."%s" AS VARCHAR)) IN (%s)`, regionCol, strings.Join(quoted, ", ")))
	}

	// Year predicate (explicit BETWEEN for ranges!).
	if yearCol != "" {
		switch {
		case len(plan.Years) > 0:
			ph := make([]string, len(plan.Years))
			qs := make([]string, len(plan.Years))
			for i, y := range plan.Years {
				ph[i] = "?"
				qs[i] = strconv.Itoa(y)
				args = append(args, y)
			}
			whereParam = append(whereParam, fmt.Sprintf(`CAST(t0."%s" AS BIGINT) IN (%s)`, yearCol, strings.Join(ph, ", ")))
			whereDisplay = append(whereDisplay, fmt.Sprintf(`CAST(t0."%s" AS BIGINT) IN (%s)`, yearCol, strings.Join(qs, ", ")))
		case plan.YearStart > 0 && plan.YearEnd > plan.YearStart:
			whereParam = append(whereParam, fmt.Sprintf(`CAST(t0."%s" AS BIGINT) BETWEEN ? AND ?`, yearCol))
			whereDisplay = append(whereDisplay, fmt.Sprintf(`CAST(t0."%s" AS BIGINT) BETWEEN %d AND %d`, yearCol, plan.YearStart, plan.YearEnd))
			args = append(args, plan.YearStart, plan.YearEnd)
		case plan.YearStart > 0:
			whereParam = append(whereParam, fmt.Sprintf(`CAST(t0."%s" AS BIGINT) = ?`, yearCol))
			whereDisplay = append(whereDisplay, fmt.Sprintf(`CAST(t0."%s" AS BIGINT) = %d`, yearCol, plan.YearStart))
			args = append(args, plan.YearStart)
		}
	}

	// ORDER BY clause.
	primaryMetricAlias := ""
	if len(plan.MetricSelects) > 0 {
		primaryMetricAlias = plan.MetricSelects[0].Alias
	}
	dir := "DESC"
	if intent.SortAsc {
		dir = "ASC"
	}

	var orderBy string
	switch intent.Operation {
	case OpTrend:
		if yearCol != "" && regionCol != "" {
			orderBy = fmt.Sprintf(`ORDER BY "year" ASC, "%s" ASC`, regionAlias)
		} else if yearCol != "" {
			orderBy = `ORDER BY "year" ASC`
		}
	case OpRank, OpExtremum, OpCompare, OpAggregate:
		if primaryMetricAlias != "" {
			if yearCol != "" && !isAgg {
				orderBy = fmt.Sprintf(`ORDER BY "%s" %s NULLS LAST, "year" DESC`, primaryMetricAlias, dir)
			} else {
				orderBy = fmt.Sprintf(`ORDER BY "%s" %s NULLS LAST`, primaryMetricAlias, dir)
			}
		}
	default:
		if yearCol != "" && regionCol != "" {
			orderBy = fmt.Sprintf(`ORDER BY "year" DESC, "%s" ASC`, regionAlias)
		} else if primaryMetricAlias != "" {
			orderBy = fmt.Sprintf(`ORDER BY "%s" %s NULLS LAST`, primaryMetricAlias, dir)
		}
	}

	limit := intent.Limit
	if limit <= 0 {
		limit = 20
	}

	assemble := func(whereParts []string) string {
		var sb strings.Builder
		sb.WriteString("SELECT ")
		sb.WriteString(strings.Join(selectExprs, ", "))
		sb.WriteString(" ")
		sb.WriteString(fromBuilder.String())
		if len(whereParts) > 0 {
			sb.WriteString(" WHERE ")
			sb.WriteString(strings.Join(whereParts, " AND "))
		}
		if len(groupByExprs) > 0 {
			sb.WriteString(" GROUP BY ")
			sb.WriteString(strings.Join(groupByExprs, ", "))
		}
		if orderBy != "" {
			sb.WriteString(" ")
			sb.WriteString(orderBy)
		}
		sb.WriteString(fmt.Sprintf(" LIMIT %d", limit))
		return sb.String()
	}

	plan.SQL = assemble(whereParam)
	plan.Args = args
	plan.DisplaySQL = assemble(whereDisplay)
	return nil
}

var (
	forbiddenSQLTokenRe = regexp.MustCompile(`(?i)\b(drop|delete|insert|update|create|alter|truncate|replace|copy|attach|detach|pragma|call|load|install|export|import|execute|grant|revoke)\b`)
	tableRefRe          = regexp.MustCompile(`(?i)\b(?:from|join)\s+"?([A-Za-z_][A-Za-z0-9_]*)"?`)
)

// ValidateReadOnlySQL strictly guards against DDL/DML, stacked statements,
// SQL comments, file-reading table functions, and references outside allowedTables.
func ValidateReadOnlySQL(sqlText string, allowedTables []string) error {
	trimmed := strings.TrimSpace(sqlText)
	if trimmed == "" {
		return errors.New("empty SQL")
	}
	if !strings.HasPrefix(strings.ToUpper(trimmed), "SELECT ") {
		return errors.New("only SELECT statements are permitted")
	}
	// Strip single-quoted string literals before checking comments/semicolons/keywords.
	scrubbed := stripSingleQuotedLiterals(trimmed)
	if strings.Contains(scrubbed, ";") || strings.Contains(scrubbed, "--") || strings.Contains(scrubbed, "/*") {
		return errors.New("stacked statements or SQL comments are forbidden")
	}
	if forbiddenSQLTokenRe.MatchString(scrubbed) {
		return fmt.Errorf("forbidden non-read-only keyword detected in SQL: %s", scrubbed)
	}
	lowerScrubbed := strings.ToLower(scrubbed)
	for _, dangerFn := range []string{"read_csv", "read_parquet", "read_json", "read_xlsx", "glob(", "httpfs"} {
		if strings.Contains(lowerScrubbed, dangerFn) {
			return fmt.Errorf("forbidden function %q in read-only query", dangerFn)
		}
	}
	if len(allowedTables) > 0 {
		allow := make(map[string]bool, len(allowedTables))
		for _, t := range allowedTables {
			allow[strings.ToLower(t)] = true
		}
		for _, m := range tableRefRe.FindAllStringSubmatch(scrubbed, -1) {
			ref := strings.ToLower(m[1])
			if !allow[ref] {
				return fmt.Errorf("table %q is not in allowed registered table list", m[1])
			}
		}
	}
	return nil
}

func stripSingleQuotedLiterals(s string) string {
	var out strings.Builder
	inQuote := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == '\'' {
			if inQuote && i+1 < len(s) && s[i+1] == '\'' {
				i++ // Escaped quote inside string literal
				continue
			}
			inQuote = !inQuote
			out.WriteByte(' ')
			continue
		}
		if !inQuote {
			out.WriteByte(ch)
		}
	}
	return out.String()
}

func escapeSQLLiteral(s string) string {
	return strings.ReplaceAll(s, "'", "''")
}

func defaultMetricLabelZH(kind MetricKind) string {
	switch kind {
	case MetricProduction:
		return "产量"
	case MetricArea:
		return "面积"
	case MetricYield:
		return "单产"
	case MetricExport:
		return "出口量"
	case MetricImport:
		return "进口量"
	case MetricTargetYield:
		return "目标单产"
	default:
		return string(kind)
	}
}

func formatYearSpan(yStart, yEnd int) string {
	if yStart == yEnd {
		return strconv.Itoa(yStart)
	}
	return fmt.Sprintf("%d-%d", yStart, yEnd)
}

func joinInts(vals []int, sep string) string {
	parts := make([]string, len(vals))
	for i, v := range vals {
		parts[i] = strconv.Itoa(v)
	}
	return strings.Join(parts, sep)
}
