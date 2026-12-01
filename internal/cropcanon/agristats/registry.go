package agristats

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// TableScope classifies the geographic or domain granularity of a canonical
// agricultural statistics table.
type TableScope string

const (
	ScopeChinaProvince TableScope = "china_province"
	ScopeASEANCountry  TableScope = "asean_country"
	ScopeGlobalCountry TableScope = "global_country"
	ScopeCropTrade     TableScope = "crop_trade"
	ScopeCropBenchmark TableScope = "crop_benchmark"
)

// MetricKind identifies canonical agricultural statistics measures.
type MetricKind string

const (
	MetricProduction  MetricKind = "production"
	MetricArea        MetricKind = "area"
	MetricYield       MetricKind = "yield"
	MetricExport      MetricKind = "export"
	MetricImport      MetricKind = "import"
	MetricTargetYield MetricKind = "target_yield"
)

// Unit identifies canonical agricultural units supported by deterministic
// conversion expressions.
type Unit string

const (
	// Mass / production units (exact rational factors relative to 1 kg).
	UnitKg     Unit = "kg"
	UnitTon    Unit = "ton"
	UnitKT     Unit = "kt"
	Unit10kTon Unit = "10k_ton"
	UnitMT     Unit = "mt"

	// Area units (exact rational factors relative to 1 mu; 1 ha = 15 mu).
	UnitMu    Unit = "mu"
	Unit10kMu Unit = "10k_mu"
	UnitHa    Unit = "ha"
	UnitKHa   Unit = "kha"
	Unit10kHa Unit = "10k_ha"

	// Yield units (exact rational factors relative to 1 kg/ha).
	UnitKgPerHa  Unit = "kg_per_ha"
	UnitTonPerHa Unit = "t_per_ha"
	UnitKgPerMu  Unit = "kg_per_mu"
	UnitTonPerMu Unit = "t_per_mu"
)

// UnitDimension groups mutually convertible units.
type UnitDimension string

const (
	DimMass  UnitDimension = "mass"
	DimArea  UnitDimension = "area"
	DimYield UnitDimension = "yield"
)

type unitDef struct {
	Dimension UnitDimension
	BaseNum   int64 // Exact integer factor into dimension base (kg, mu, or kg/ha).
	LabelZH   string
	LabelEN   string
}

var unitDefs = map[Unit]unitDef{
	// Mass base = 1 kg
	UnitKg:     {Dimension: DimMass, BaseNum: 1, LabelZH: "千克", LabelEN: "kg"},
	UnitTon:    {Dimension: DimMass, BaseNum: 1_000, LabelZH: "吨", LabelEN: "t"},
	UnitKT:     {Dimension: DimMass, BaseNum: 1_000_000, LabelZH: "千吨", LabelEN: "kt"},
	Unit10kTon: {Dimension: DimMass, BaseNum: 10_000_000, LabelZH: "万吨", LabelEN: "10k t"},
	UnitMT:     {Dimension: DimMass, BaseNum: 1_000_000_000, LabelZH: "百万吨", LabelEN: "Mt"},

	// Area base = 1 mu (1 ha = 15 mu exactly)
	UnitMu:    {Dimension: DimArea, BaseNum: 1, LabelZH: "亩", LabelEN: "mu"},
	Unit10kMu: {Dimension: DimArea, BaseNum: 10_000, LabelZH: "万亩", LabelEN: "10k mu"},
	UnitHa:    {Dimension: DimArea, BaseNum: 15, LabelZH: "公顷", LabelEN: "ha"},
	UnitKHa:   {Dimension: DimArea, BaseNum: 15_000, LabelZH: "千公顷", LabelEN: "kha"},
	Unit10kHa: {Dimension: DimArea, BaseNum: 150_000, LabelZH: "万公顷", LabelEN: "10k ha"},

	// Yield base = 1 kg/ha (1 kg/mu = 15 kg/ha; 1 t/ha = 1000 kg/ha; 1 t/mu = 15000 kg/ha)
	UnitKgPerHa:  {Dimension: DimYield, BaseNum: 1, LabelZH: "千克/公顷", LabelEN: "kg/ha"},
	UnitTonPerHa: {Dimension: DimYield, BaseNum: 1_000, LabelZH: "吨/公顷", LabelEN: "t/ha"},
	UnitKgPerMu:  {Dimension: DimYield, BaseNum: 15, LabelZH: "公斤/亩", LabelEN: "kg/mu"},
	UnitTonPerMu: {Dimension: DimYield, BaseNum: 15_000, LabelZH: "吨/亩", LabelEN: "t/mu"},
}

// UnitDisplayLabel returns a concise human-readable unit label (Chinese + code).
func UnitDisplayLabel(u Unit) string {
	if d, ok := unitDefs[u]; ok {
		return d.LabelZH
	}
	return string(u)
}

// UnitDimensionOf returns the physical dimension of u.
func UnitDimensionOf(u Unit) (UnitDimension, bool) {
	d, ok := unitDefs[u]
	if !ok {
		return "", false
	}
	return d.Dimension, true
}

// UnitConversionRational returns the reduced exact rational multiplier num/den
// that converts a scalar from `from` into `to`.
func UnitConversionRational(from, to Unit) (*big.Int, *big.Int, error) {
	fd, ok := unitDefs[from]
	if !ok {
		return nil, nil, fmt.Errorf("unknown source unit %q", from)
	}
	td, ok := unitDefs[to]
	if !ok {
		return nil, nil, fmt.Errorf("unknown target unit %q", to)
	}
	if fd.Dimension != td.Dimension {
		return nil, nil, fmt.Errorf("incompatible unit dimensions: %s (%s) -> %s (%s)", from, fd.Dimension, to, td.Dimension)
	}
	num := big.NewInt(fd.BaseNum)
	den := big.NewInt(td.BaseNum)
	rNum, rDen := reduceRational(num, den)
	return rNum, rDen, nil
}

func reduceRational(num, den *big.Int) (*big.Int, *big.Int) {
	g := new(big.Int).GCD(nil, nil, new(big.Int).Abs(num), new(big.Int).Abs(den))
	if g.Sign() > 0 {
		return new(big.Int).Quo(num, g), new(big.Int).Quo(den, g)
	}
	return num, den
}

// UnitConversionFactor returns the float64 conversion multiplier from `from` to `to`.
func UnitConversionFactor(from, to Unit) (float64, error) {
	num, den, err := UnitConversionRational(from, to)
	if err != nil {
		return 0, err
	}
	r := new(big.Rat).SetFrac(num, den)
	f, _ := r.Float64()
	return f, nil
}

// ConvertUnit deterministically converts value from `from` to `to`.
func ConvertUnit(value float64, from, to Unit) (float64, error) {
	if from == to {
		return value, nil
	}
	num, den, err := UnitConversionRational(from, to)
	if err != nil {
		return 0, err
	}
	nFloat, _ := new(big.Float).SetInt(num).Float64()
	dFloat, _ := new(big.Float).SetInt(den).Float64()
	return value * nFloat / dFloat, nil
}

// SQLExprConvertUnit builds an exact DuckDB DOUBLE SQL expression converting
// sqlExpr from `from` to `to` without lossy repeating-decimal literals.
func SQLExprConvertUnit(sqlExpr string, from, to Unit) (string, string, error) {
	if from == to {
		return fmt.Sprintf("TRY_CAST(%s AS DOUBLE)", sqlExpr), "1", nil
	}
	num, den, err := UnitConversionRational(from, to)
	if err != nil {
		return "", "", err
	}
	if den.Cmp(big.NewInt(1)) == 0 {
		return fmt.Sprintf("(TRY_CAST(%s AS DOUBLE) * %s.0)", sqlExpr, num.String()),
			fmt.Sprintf("* %s", num.String()), nil
	}
	if num.Cmp(big.NewInt(1)) == 0 {
		return fmt.Sprintf("(TRY_CAST(%s AS DOUBLE) / %s.0)", sqlExpr, den.String()),
			fmt.Sprintf("/ %s", den.String()), nil
	}
	return fmt.Sprintf("(TRY_CAST(%s AS DOUBLE) * %s.0 / %s.0)", sqlExpr, num.String(), den.String()),
		fmt.Sprintf("* %s / %s", num.String(), den.String()), nil
}

// DerivedYieldRational returns the exact reduced rational multiplier num/den such
// that (production / area) * (num / den) yields `targetYieldUnit`.
//
// Derivation:
//   prod_kg       = prod * prodUnit.BaseNum
//   area_ha       = area * areaUnit.BaseNum / 15
//   yield_kg_ha   = (prod * prodUnit.BaseNum * 15) / (area * areaUnit.BaseNum)
//   yield_target  = yield_kg_ha / targetYieldUnit.BaseNum
func DerivedYieldRational(prodUnit, areaUnit, targetYieldUnit Unit) (*big.Int, *big.Int, error) {
	pd, ok := unitDefs[prodUnit]
	if !ok || pd.Dimension != DimMass {
		return nil, nil, fmt.Errorf("invalid production unit %q", prodUnit)
	}
	ad, ok := unitDefs[areaUnit]
	if !ok || ad.Dimension != DimArea {
		return nil, nil, fmt.Errorf("invalid area unit %q", areaUnit)
	}
	yd, ok := unitDefs[targetYieldUnit]
	if !ok || yd.Dimension != DimYield {
		return nil, nil, fmt.Errorf("invalid yield unit %q", targetYieldUnit)
	}
	num := new(big.Int).Mul(big.NewInt(pd.BaseNum), big.NewInt(15))
	den := new(big.Int).Mul(big.NewInt(ad.BaseNum), big.NewInt(yd.BaseNum))
	rNum, rDen := reduceRational(num, den)
	return rNum, rDen, nil
}

// SQLExprDerivedYield constructs a zero-safe exact DuckDB SQL expression
// computing yield from separate production and area expressions (potentially
// across joined tables) into targetYieldUnit.
func SQLExprDerivedYield(prodExpr string, prodUnit Unit, areaExpr string, areaUnit Unit, targetYieldUnit Unit) (string, string, error) {
	num, den, err := DerivedYieldRational(prodUnit, areaUnit, targetYieldUnit)
	if err != nil {
		return "", "", err
	}
	ratioExpr := fmt.Sprintf("(TRY_CAST(%s AS DOUBLE) / NULLIF(TRY_CAST(%s AS DOUBLE), 0.0))", prodExpr, areaExpr)
	switch {
	case num.Cmp(big.NewInt(1)) == 0 && den.Cmp(big.NewInt(1)) == 0:
		return ratioExpr, fmt.Sprintf("production(%s) / area(%s) -> %s", prodUnit, areaUnit, targetYieldUnit), nil
	case den.Cmp(big.NewInt(1)) == 0:
		return fmt.Sprintf("(%s * %s.0)", ratioExpr, num.String()),
			fmt.Sprintf("production(%s) / area(%s) * %s -> %s", prodUnit, areaUnit, num.String(), targetYieldUnit), nil
	case num.Cmp(big.NewInt(1)) == 0:
		return fmt.Sprintf("(%s / %s.0)", ratioExpr, den.String()),
			fmt.Sprintf("production(%s) / area(%s) / %s -> %s", prodUnit, areaUnit, den.String(), targetYieldUnit), nil
	default:
		return fmt.Sprintf("(%s * %s.0 / %s.0)", ratioExpr, num.String(), den.String()),
			fmt.Sprintf("production(%s) / area(%s) * %s / %s -> %s", prodUnit, areaUnit, num.String(), den.String(), targetYieldUnit), nil
	}
}

var safeIdentRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ValidateIdentifier ensures a SQL table or column identifier contains only
// safe ASCII identifier characters.
func ValidateIdentifier(ident string) error {
	if !safeIdentRe.MatchString(ident) {
		return fmt.Errorf("invalid SQL identifier %q", ident)
	}
	return nil
}

// DimensionColumns maps logical dimensions onto physical column names in a table.
type DimensionColumns struct {
	Crop        string `json:"crop,omitempty"`
	Region      string `json:"region,omitempty"`
	RegionCode  string `json:"region_code,omitempty"`
	Province    string `json:"province,omitempty"`
	Country     string `json:"country,omitempty"`
	RegionGroup string `json:"region_group,omitempty"`
	Year        string `json:"year,omitempty"`
}

// PrimaryRegionColumn returns the physical column holding the region/province/country name.
func (d DimensionColumns) PrimaryRegionColumn() string {
	switch {
	case d.Province != "":
		return d.Province
	case d.Country != "":
		return d.Country
	case d.Region != "":
		return d.Region
	default:
		return ""
	}
}

// MetricColumn describes a typed numeric column in a registered table.
type MetricColumn struct {
	Column   string `json:"column"`
	Unit     Unit   `json:"unit"`
	Label    string `json:"label,omitempty"`
	Decimals int    `json:"decimals,omitempty"`
}

// SourceFormat identifies how a registered table is loaded into DuckDB.
type SourceFormat string

const (
	SourceFormatCSV         SourceFormat = "csv"
	SourceFormatParquet     SourceFormat = "parquet"
	SourceFormatInlineCSV   SourceFormat = "inline_csv"
	SourceFormatDuckDBTable SourceFormat = "duckdb_table"
)

// TableSpec defines a registered canonical agricultural statistics table.
type TableSpec struct {
	Name         string                      `json:"name"`
	DisplayName  string                      `json:"display_name"`
	Scope        TableScope                  `json:"scope"`
	SourceName   string                      `json:"source_name"`
	SourceFormat SourceFormat                `json:"source_format"`
	FilePath     string                      `json:"file_path,omitempty"`
	InlineCSV    string                      `json:"inline_csv,omitempty"`
	YearMin      int                         `json:"year_min"`
	YearMax      int                         `json:"year_max"`
	DefaultCrops []string                    `json:"default_crops,omitempty"`
	Dimensions   DimensionColumns            `json:"dimensions"`
	Metrics      map[MetricKind]MetricColumn `json:"metrics"`
	Priority     int                         `json:"priority,omitempty"`
}

// SupportsCrop reports whether this table can answer queries for canonicalCrop.
func (t *TableSpec) SupportsCrop(canonicalCrop string) bool {
	if canonicalCrop == "" {
		return true
	}
	if len(t.DefaultCrops) == 0 {
		// Table has a multi-crop column; assume eligible unless explicitly restricted.
		return t.Dimensions.Crop != ""
	}
	for _, c := range t.DefaultCrops {
		if strings.EqualFold(strings.TrimSpace(c), canonicalCrop) {
			return true
		}
	}
	return false
}

// HasMetric reports whether this table exposes a native column for kind.
func (t *TableSpec) HasMetric(kind MetricKind) bool {
	if t == nil || len(t.Metrics) == 0 {
		return false
	}
	col, ok := t.Metrics[kind]
	return ok && col.Column != ""
}

// JoinKeyPair maps one join key column on the left table to one on the right table.
type JoinKeyPair struct {
	LeftColumn  string `json:"left_column"`
	RightColumn string `json:"right_column"`
}

// JoinEdge connects two registered tables in the Registry's Join Key Graph.
type JoinEdge struct {
	LeftTable   string        `json:"left_table"`
	RightTable  string        `json:"right_table"`
	JoinType    string        `json:"join_type,omitempty"` // INNER (default) or LEFT
	Keys        []JoinKeyPair `json:"keys"`
	Weight      int           `json:"weight,omitempty"` // Lower weight is preferred (default 1)
	Description string        `json:"description,omitempty"`
}

// JoinStep represents one directed step in a planned multi-table Join tree.
type JoinStep struct {
	FromTable   string
	ToTable     string
	JoinType    string
	Keys        []JoinKeyPair // LeftColumn belongs to FromTable, RightColumn to ToTable
	Description string
}

// Registry holds canonical agricultural statistics tables and their Join Key Graph.
type Registry struct {
	tables     map[string]*TableSpec
	tableOrder []string
	edges      []JoinEdge
}

// NewRegistry creates an empty canonical agricultural statistics registry.
func NewRegistry() *Registry {
	return &Registry{
		tables: make(map[string]*TableSpec),
	}
}

// RegisterTable validates and adds a table specification to the registry.
func (r *Registry) RegisterTable(spec TableSpec) error {
	if err := ValidateIdentifier(spec.Name); err != nil {
		return fmt.Errorf("table name: %w", err)
	}
	if spec.DisplayName == "" {
		spec.DisplayName = spec.Name
	}
	if spec.SourceFormat == "" {
		switch {
		case spec.InlineCSV != "":
			spec.SourceFormat = SourceFormatInlineCSV
		case strings.HasSuffix(strings.ToLower(spec.FilePath), ".parquet"):
			spec.SourceFormat = SourceFormatParquet
		case spec.FilePath != "":
			spec.SourceFormat = SourceFormatCSV
		default:
			spec.SourceFormat = SourceFormatDuckDBTable
		}
	}
	for _, col := range []string{
		spec.Dimensions.Crop,
		spec.Dimensions.Region,
		spec.Dimensions.RegionCode,
		spec.Dimensions.Province,
		spec.Dimensions.Country,
		spec.Dimensions.RegionGroup,
		spec.Dimensions.Year,
	} {
		if col != "" {
			if err := ValidateIdentifier(col); err != nil {
				return fmt.Errorf("table %s dimension column: %w", spec.Name, err)
			}
		}
	}
	for kind, mc := range spec.Metrics {
		if err := ValidateIdentifier(mc.Column); err != nil {
			return fmt.Errorf("table %s metric %s column: %w", spec.Name, kind, err)
		}
		if mc.Unit != "" {
			if _, ok := unitDefs[mc.Unit]; !ok {
				return fmt.Errorf("table %s metric %s unknown unit %q", spec.Name, kind, mc.Unit)
			}
		}
	}
	if spec.YearMin > 0 && spec.YearMax > 0 && spec.YearMin > spec.YearMax {
		return fmt.Errorf("table %s invalid year range %d..%d", spec.Name, spec.YearMin, spec.YearMax)
	}

	cp := spec
	cp.Metrics = make(map[MetricKind]MetricColumn, len(spec.Metrics))
	for k, v := range spec.Metrics {
		cp.Metrics[k] = v
	}
	cp.DefaultCrops = append([]string(nil), spec.DefaultCrops...)

	if _, exists := r.tables[cp.Name]; !exists {
		r.tableOrder = append(r.tableOrder, cp.Name)
	}
	r.tables[cp.Name] = &cp
	return nil
}

// RegisterJoinEdge validates and adds an explicit Join edge between two tables.
func (r *Registry) RegisterJoinEdge(edge JoinEdge) error {
	if err := ValidateIdentifier(edge.LeftTable); err != nil {
		return fmt.Errorf("join left_table: %w", err)
	}
	if err := ValidateIdentifier(edge.RightTable); err != nil {
		return fmt.Errorf("join right_table: %w", err)
	}
	if edge.LeftTable == edge.RightTable {
		return errors.New("join edge cannot connect a table to itself")
	}
	if len(edge.Keys) == 0 {
		return fmt.Errorf("join edge %s <-> %s requires at least one key pair", edge.LeftTable, edge.RightTable)
	}
	for _, kp := range edge.Keys {
		if err := ValidateIdentifier(kp.LeftColumn); err != nil {
			return fmt.Errorf("join left_column: %w", err)
		}
		if err := ValidateIdentifier(kp.RightColumn); err != nil {
			return fmt.Errorf("join right_column: %w", err)
		}
	}
	jt := strings.ToUpper(strings.TrimSpace(edge.JoinType))
	if jt == "" {
		jt = "INNER"
	}
	if jt != "INNER" && jt != "LEFT" {
		return fmt.Errorf("unsupported join_type %q (allowed: INNER, LEFT)", edge.JoinType)
	}
	weight := edge.Weight
	if weight <= 0 {
		weight = 1
	}
	cp := edge
	cp.JoinType = jt
	cp.Weight = weight
	cp.Keys = append([]JoinKeyPair(nil), edge.Keys...)
	r.edges = append(r.edges, cp)
	return nil
}

// Table looks up a registered table by name.
func (r *Registry) Table(name string) (*TableSpec, bool) {
	if r == nil {
		return nil, false
	}
	t, ok := r.tables[name]
	return t, ok
}

// Tables returns all registered tables in registration order.
func (r *Registry) Tables() []*TableSpec {
	if r == nil {
		return nil
	}
	out := make([]*TableSpec, 0, len(r.tableOrder))
	for _, name := range r.tableOrder {
		if t, ok := r.tables[name]; ok {
			out = append(out, t)
		}
	}
	return out
}

// Edges returns a copy of all registered Join edges.
func (r *Registry) Edges() []JoinEdge {
	if r == nil {
		return nil
	}
	out := make([]JoinEdge, len(r.edges))
	copy(out, r.edges)
	return out
}

// TableCount returns the number of registered canonical tables.
func (r *Registry) TableCount() int {
	if r == nil {
		return 0
	}
	return len(r.tables)
}

type weightedStep struct {
	step   JoinStep
	weight int
}

// FindJoinPath finds the lowest-weight Join path between fromTable and toTable
// in the Registry's Join Key Graph (using Dijkstra over non-negative edge weights).
func (r *Registry) FindJoinPath(fromTable, toTable string) ([]JoinStep, bool) {
	if r == nil {
		return nil, false
	}
	if fromTable == toTable {
		return nil, true
	}
	if _, ok := r.tables[fromTable]; !ok {
		return nil, false
	}
	if _, ok := r.tables[toTable]; !ok {
		return nil, false
	}

	adj := make(map[string][]weightedStep)
	for _, e := range r.edges {
		if _, ok := r.tables[e.LeftTable]; !ok {
			continue
		}
		if _, ok := r.tables[e.RightTable]; !ok {
			continue
		}
		forward := JoinStep{
			FromTable:   e.LeftTable,
			ToTable:     e.RightTable,
			JoinType:    e.JoinType,
			Keys:        append([]JoinKeyPair(nil), e.Keys...),
			Description: e.Description,
		}
		adj[e.LeftTable] = append(adj[e.LeftTable], weightedStep{step: forward, weight: e.Weight})

		revKeys := make([]JoinKeyPair, len(e.Keys))
		for i, kp := range e.Keys {
			revKeys[i] = JoinKeyPair{LeftColumn: kp.RightColumn, RightColumn: kp.LeftColumn}
		}
		reverse := JoinStep{
			FromTable:   e.RightTable,
			ToTable:     e.LeftTable,
			JoinType:    e.JoinType,
			Keys:        revKeys,
			Description: e.Description,
		}
		adj[e.RightTable] = append(adj[e.RightTable], weightedStep{step: reverse, weight: e.Weight})
	}

	dist := map[string]int{fromTable: 0}
	prev := map[string]JoinStep{}
	visited := map[string]bool{}

	for {
		curr := ""
		bestDist := -1
		// Deterministic tie-break by table name.
		nodes := make([]string, 0, len(dist))
		for n := range dist {
			if !visited[n] {
				nodes = append(nodes, n)
			}
		}
		sort.Strings(nodes)
		for _, n := range nodes {
			d := dist[n]
			if bestDist < 0 || d < bestDist {
				bestDist = d
				curr = n
			}
		}
		if curr == "" {
			break
		}
		if curr == toTable {
			break
		}
		visited[curr] = true
		for _, nxt := range adj[curr] {
			if visited[nxt.step.ToTable] {
				continue
			}
			nd := bestDist + nxt.weight
			if prevDist, seen := dist[nxt.step.ToTable]; !seen || nd < prevDist {
				dist[nxt.step.ToTable] = nd
				prev[nxt.step.ToTable] = nxt.step
			}
		}
	}

	if _, reached := dist[toTable]; !reached {
		return nil, false
	}
	var rev []JoinStep
	for cur := toTable; cur != fromTable; {
		st, ok := prev[cur]
		if !ok {
			return nil, false
		}
		rev = append(rev, st)
		cur = st.FromTable
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev, true
}

// FindJoinTree connects baseTable to every table in requiredTables without
// duplicate joins, preserving topological join order.
func (r *Registry) FindJoinTree(baseTable string, requiredTables []string) ([]JoinStep, bool) {
	included := map[string]bool{baseTable: true}
	var steps []JoinStep
	for _, target := range requiredTables {
		if included[target] {
			continue
		}
		// Find shortest path from any already-included table to target.
		var bestPath []JoinStep
		candidates := make([]string, 0, len(included))
		for inc := range included {
			candidates = append(candidates, inc)
		}
		sort.Strings(candidates)
		for _, src := range candidates {
			path, ok := r.FindJoinPath(src, target)
			if !ok {
				continue
			}
			if bestPath == nil || len(path) < len(bestPath) {
				bestPath = path
			}
		}
		if bestPath == nil {
			return nil, false
		}
		for _, st := range bestPath {
			if included[st.ToTable] {
				continue
			}
			included[st.ToTable] = true
			steps = append(steps, st)
		}
	}
	return steps, true
}

// CatalogManifest is the JSON schema for loading a canonical agricultural
// statistics directory via LoadCatalogFromDir.
type CatalogManifest struct {
	Tables []TableSpec `json:"tables"`
	Joins  []JoinEdge  `json:"joins,omitempty"`
}

// LoadCatalogFromDir loads a catalog.json manifest and resolves relative table
// CSV/Parquet paths against dir.
func LoadCatalogFromDir(dir string) (*Registry, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil, errors.New("agristats catalog directory is empty")
	}
	manifestPath := filepath.Join(dir, "catalog.json")
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return nil, fmt.Errorf("read agristats catalog manifest %s: %w", manifestPath, err)
	}
	var manifest CatalogManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return nil, fmt.Errorf("parse agristats catalog manifest %s: %w", manifestPath, err)
	}
	reg := NewRegistry()
	for _, tbl := range manifest.Tables {
		if tbl.FilePath != "" && !filepath.IsAbs(tbl.FilePath) {
			tbl.FilePath = filepath.Join(dir, tbl.FilePath)
		}
		if err := reg.RegisterTable(tbl); err != nil {
			return nil, err
		}
	}
	for _, edge := range manifest.Joins {
		if err := reg.RegisterJoinEdge(edge); err != nil {
			return nil, err
		}
	}
	return reg, nil
}
