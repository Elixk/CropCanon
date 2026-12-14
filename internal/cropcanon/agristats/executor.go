package agristats

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "github.com/duckdb/duckdb-go/v2"
)

// EnvCatalogDir configures an optional directory containing catalog.json and
// canonical agricultural statistics CSV/Parquet tables for auto-loading.
const EnvCatalogDir = "CROP_AGRISTATS_DIR"

const defaultQueryTimeout = 10 * time.Second

// Engine executes deterministic multi-table agricultural statistics queries
// over an embedded DuckDB instance.
type Engine struct {
	mu       sync.RWMutex
	db       *sql.DB
	ownsDB   bool
	registry *Registry
	loaded   map[string]bool
	timeout  time.Duration
}

// NewEngine creates an Engine backed by a dedicated in-memory embedded DuckDB.
func NewEngine(registry *Registry) (*Engine, error) {
	if registry == nil {
		registry = NewRegistry()
	}
	db, err := sql.Open("duckdb", ":memory:")
	if err != nil {
		return nil, fmt.Errorf("open embedded duckdb: %w", err)
	}
	// Keep a single connection for in-memory DuckDB so all queries share the
	// exact loaded catalog tables cleanly.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	return &Engine{
		db:       db,
		ownsDB:   true,
		registry: registry,
		loaded:   make(map[string]bool),
		timeout:  defaultQueryTimeout,
	}, nil
}

// NewEngineWithDB creates an Engine backed by an existing *sql.DB DuckDB handle.
// Callers retain ownership of db; Close will not close db.
func NewEngineWithDB(db *sql.DB, registry *Registry) (*Engine, error) {
	if db == nil {
		return nil, errors.New("duckdb handle must not be nil")
	}
	if registry == nil {
		registry = NewRegistry()
	}
	return &Engine{
		db:       db,
		ownsDB:   false,
		registry: registry,
		loaded:   make(map[string]bool),
		timeout:  defaultQueryTimeout,
	}, nil
}

// LoadEngineFromEnv loads a canonical catalog from CROP_AGRISTATS_DIR if set.
// Returns (nil, nil) when the environment variable is unset or empty.
func LoadEngineFromEnv() (*Engine, error) {
	dir := strings.TrimSpace(os.Getenv(EnvCatalogDir))
	if dir == "" {
		return nil, nil
	}
	reg, err := LoadCatalogFromDir(dir)
	if err != nil {
		return nil, err
	}
	return NewEngine(reg)
}

// SetTimeout overrides the per-query DuckDB execution timeout.
func (e *Engine) SetTimeout(d time.Duration) {
	if e == nil || d <= 0 {
		return
	}
	e.mu.Lock()
	e.timeout = d
	e.mu.Unlock()
}

// Registry returns the underlying canonical table catalog.
func (e *Engine) Registry() *Registry {
	if e == nil {
		return nil
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.registry
}

// HasTables reports whether at least one canonical table is registered.
func (e *Engine) HasTables() bool {
	if e == nil {
		return false
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.registry != nil && e.registry.TableCount() > 0
}

// Close releases the underlying embedded DuckDB handle if owned by the Engine.
func (e *Engine) Close() error {
	if e == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.ownsDB && e.db != nil {
		err := e.db.Close()
		e.db = nil
		return err
	}
	return nil
}

// EnsureLoaded materializes all registered CSV/Parquet/inline tables into DuckDB
// idempotently.
func (e *Engine) EnsureLoaded(ctx context.Context) error {
	if e == nil || e.registry == nil {
		return errors.New("agristats engine is not initialized")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.ensureLoadedLocked(ctx, e.registry.Tables())
}

func (e *Engine) ensureLoadedLocked(ctx context.Context, tables []*TableSpec) error {
	if e.db == nil {
		return errors.New("agristats duckdb connection is closed")
	}
	for _, tbl := range tables {
		if e.loaded[tbl.Name] {
			continue
		}
		if err := e.loadTableLocked(ctx, tbl); err != nil {
			return fmt.Errorf("load agristats table %q: %w", tbl.Name, err)
		}
		e.loaded[tbl.Name] = true
	}
	return nil
}

func (e *Engine) loadTableLocked(ctx context.Context, tbl *TableSpec) error {
	switch tbl.SourceFormat {
	case SourceFormatDuckDBTable:
		// Table is expected to exist in the attached DuckDB instance.
		return nil
	case SourceFormatCSV:
		if strings.TrimSpace(tbl.FilePath) == "" {
			return errors.New("csv file_path is empty")
		}
		stmt := fmt.Sprintf(
			`CREATE OR REPLACE TABLE "%s" AS SELECT * FROM read_csv_auto('%s', header=true, all_varchar=true)`,
			tbl.Name, escapeSQLLiteral(tbl.FilePath),
		)
		_, err := e.db.ExecContext(ctx, stmt)
		return err
	case SourceFormatParquet:
		if strings.TrimSpace(tbl.FilePath) == "" {
			return errors.New("parquet file_path is empty")
		}
		stmt := fmt.Sprintf(
			`CREATE OR REPLACE TABLE "%s" AS SELECT * FROM read_parquet('%s')`,
			tbl.Name, escapeSQLLiteral(tbl.FilePath),
		)
		_, err := e.db.ExecContext(ctx, stmt)
		return err
	case SourceFormatInlineCSV:
		if strings.TrimSpace(tbl.InlineCSV) == "" {
			return errors.New("inline_csv content is empty")
		}
		tmpDir, err := os.MkdirTemp("", "cropcanon-agristats-*")
		if err != nil {
			return fmt.Errorf("create temp csv dir: %w", err)
		}
		defer func() { _ = os.RemoveAll(tmpDir) }()
		csvPath := filepath.Join(tmpDir, tbl.Name+".csv")
		if err := os.WriteFile(csvPath, []byte(tbl.InlineCSV), 0o600); err != nil {
			return fmt.Errorf("write temp csv: %w", err)
		}
		stmt := fmt.Sprintf(
			`CREATE OR REPLACE TABLE "%s" AS SELECT * FROM read_csv_auto('%s', header=true, all_varchar=true)`,
			tbl.Name, escapeSQLLiteral(csvPath),
		)
		_, err = e.db.ExecContext(ctx, stmt)
		return err
	default:
		return fmt.Errorf("unsupported source format %q", tbl.SourceFormat)
	}
}

// Query routes, plans, validates, and executes a natural-language agricultural
// statistics query deterministically against embedded DuckDB.
//
// When the query does not match any registered canonical statistics table (or
// targets an ad-hoc uploaded user file), Query returns (&AgriStatsResult{Matched: false}, nil)
// so callers can fall back losslessly to general single-table analysis or RAG.
func (e *Engine) Query(ctx context.Context, queryText string) (*AgriStatsResult, error) {
	if e == nil || !e.HasTables() {
		return &AgriStatsResult{Query: strings.TrimSpace(queryText), Matched: false}, nil
	}

	e.mu.RLock()
	reg := e.registry
	timeout := e.timeout
	e.mu.RUnlock()

	intent := RouteQuery(reg, queryText)
	if !intent.Matched {
		return &AgriStatsResult{Query: intent.RawQuery, Matched: false}, nil
	}

	plan, err := BuildPlan(reg, intent)
	if err != nil {
		// Unresolvable metric/join for this canonical catalog -> signal fallback cleanly.
		return &AgriStatsResult{Query: intent.RawQuery, Matched: false}, nil
	}

	// Never execute a partial ranking or fall through to generation on conflicted data.
	if plan.OutOfRange || plan.SourceConflict {
		res := &AgriStatsResult{
			Query:          intent.RawQuery,
			Matched:        true,
			OutOfRange:     plan.OutOfRange,
			SourceConflict: plan.SourceConflict,
			Scope:          intent.Scope,
			Operation:      intent.Operation,
			Crop:           intent.Crop,
			TablesUsed:     plan.Source.Tables,
			JoinPath:       plan.JoinPath,
			Source:         plan.Source,
			RowCount:       0,
		}
		res.SummaryMarkdown = FormatSummaryMarkdown(res)
		return res, nil
	}

	if timeout <= 0 {
		timeout = defaultQueryTimeout
	}
	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// Serialize lazy load + DuckDB query safely on single-connection in-memory DB.
	e.mu.Lock()
	if err := e.ensureLoadedLocked(execCtx, plan.TablesUsed); err != nil {
		e.mu.Unlock()
		return nil, err
	}
	rows, err := e.executePlanLocked(execCtx, plan)
	e.mu.Unlock()
	if err != nil {
		return nil, err
	}

	units := make(map[string]string, len(plan.MetricSelects))
	for _, ms := range plan.MetricSelects {
		units[ms.Alias] = string(ms.Unit)
	}

	res := &AgriStatsResult{
		Query:           intent.RawQuery,
		Matched:         true,
		Scope:           intent.Scope,
		Operation:       intent.Operation,
		Crop:            intent.Crop,
		TablesUsed:      plan.Source.Tables,
		JoinPath:        plan.JoinPath,
		SQL:             plan.DisplaySQL,
		Source:          plan.Source,
		Columns:         plan.Columns,
		Rows:            rows,
		RowCount:        len(rows),
		Units:           units,
		UnitConversions: plan.UnitConversions,
	}
	res.ChartSpec = BuildChartSpec(plan, plan.Columns, rows)
	res.SummaryMarkdown = FormatSummaryMarkdown(res)
	return res, nil
}

func (e *Engine) executePlanLocked(ctx context.Context, plan *QueryPlan) ([]map[string]any, error) {
	if e.db == nil {
		return nil, errors.New("agristats duckdb connection is closed")
	}
	sqlRows, err := e.db.QueryContext(ctx, plan.SQL, plan.Args...)
	if err != nil {
		return nil, fmt.Errorf("execute agristats SQL (%s): %w", plan.DisplaySQL, err)
	}
	defer func() { _ = sqlRows.Close() }()

	colNames, err := sqlRows.Columns()
	if err != nil {
		return nil, fmt.Errorf("read result columns: %w", err)
	}
	colTypeMap := make(map[string]string, len(plan.Columns))
	for _, c := range plan.Columns {
		colTypeMap[c.Key] = c.Type
	}

	out := make([]map[string]any, 0)
	for sqlRows.Next() {
		rawVals := make([]any, len(colNames))
		ptrs := make([]any, len(colNames))
		for i := range rawVals {
			ptrs[i] = &rawVals[i]
		}
		if err := sqlRows.Scan(ptrs...); err != nil {
			return nil, fmt.Errorf("scan agristats row: %w", err)
		}
		row := make(map[string]any, len(colNames))
		for i, name := range colNames {
			row[name] = normalizeScannedValue(rawVals[i], colTypeMap[name])
		}
		out = append(out, row)
	}
	if err := sqlRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate agristats rows: %w", err)
	}
	return out, nil
}

func normalizeScannedValue(val any, colType string) any {
	if val == nil {
		return nil
	}
	switch v := val.(type) {
	case float64:
		if colType == "integer" {
			return int64(v)
		}
		return v
	case float32:
		if colType == "integer" {
			return int64(v)
		}
		return float64(v)
	case int64:
		if colType == "number" {
			return float64(v)
		}
		return v
	case int32:
		if colType == "number" {
			return float64(v)
		}
		return int64(v)
	case int16:
		if colType == "number" {
			return float64(v)
		}
		return int64(v)
	case int8:
		if colType == "number" {
			return float64(v)
		}
		return int64(v)
	case int:
		if colType == "number" {
			return float64(v)
		}
		return int64(v)
	case uint64:
		if colType == "number" {
			return float64(v)
		}
		return int64(v)
	case uint32:
		if colType == "number" {
			return float64(v)
		}
		return int64(v)
	case []byte:
		s := string(v)
		return parseStringForType(s, colType)
	case string:
		return parseStringForType(v, colType)
	case fmt.Stringer:
		return parseStringForType(v.String(), colType)
	default:
		return fmt.Sprintf("%v", v)
	}
}

func parseStringForType(s string, colType string) any {
	trimmed := strings.TrimSpace(s)
	switch colType {
	case "integer":
		if iv, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
			return iv
		}
		if fv, err := strconv.ParseFloat(trimmed, 64); err == nil {
			return int64(fv)
		}
		return trimmed
	case "number":
		if fv, err := strconv.ParseFloat(trimmed, 64); err == nil {
			return fv
		}
		return trimmed
	default:
		return trimmed
	}
}
