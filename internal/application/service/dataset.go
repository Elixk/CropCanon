package service

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/parquet-go/parquet-go"
)

// DatasetService provides operations for working with datasets, including
// default parquet samples and CropCanon Agronomy Bench datasets
// (SugarcaneLit, AgriLit, CropBridge, Stats).
type DatasetService struct {
	mu             sync.RWMutex
	imported       map[string][]*types.QAPair
	storageDir     string
	defaultDataDir string
}

// NewDatasetService creates a new DatasetService instance.
// When CROP_EVAL_DATASET_DIR is set, imported datasets are also persisted on disk across restarts.
func NewDatasetService() interfaces.DatasetService {
	return NewDatasetServiceWithDir(strings.TrimSpace(os.Getenv("CROP_EVAL_DATASET_DIR")))
}

// NewDatasetServiceWithDir creates a DatasetService with an explicit optional persistence directory.
func NewDatasetServiceWithDir(storageDir string) *DatasetService {
	return &DatasetService{
		imported:       make(map[string][]*types.QAPair),
		storageDir:     strings.TrimSpace(storageDir),
		defaultDataDir: "./dataset/samples",
	}
}

// TextInfo represents text data with ID in parquet format
type TextInfo struct {
	ID   int64  `parquet:"id"`   // Unique identifier
	Text string `parquet:"text"` // Text content
}

// RelsInfo represents question-passage relations in parquet format
type RelsInfo struct {
	QID int64 `parquet:"qid"` // Question ID
	PID int64 `parquet:"pid"` // Passage ID
}

// QaInfo represents question-answer relations in parquet format
type QaInfo struct {
	QID int64 `parquet:"qid"` // Question ID
	AID int64 `parquet:"aid"` // Answer ID
}

// NormalizeAgronomyDatasetFormat canonicalizes dataset format identifiers.
func NormalizeAgronomyDatasetFormat(format string) string {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "sugarcanelit", "sugarcane_lit", "sugarcane":
		return types.DatasetFormatSugarcaneLit
	case "agrilit", "agri_lit", "agronomy":
		return types.DatasetFormatAgriLit
	case "cropbridge", "crop_bridge":
		return types.DatasetFormatCropBridge
	case "stats", "agristats", "stats-8", "stats8":
		return types.DatasetFormatStats
	case "", "default":
		return types.DatasetFormatDefault
	default:
		return strings.TrimSpace(format)
	}
}

type rawAgronomyCase struct {
	QID             int      `json:"qid"`
	ID              any      `json:"id"`
	CaseID          string   `json:"case_id"`
	ItemID          string   `json:"item_id"`
	Question        string   `json:"question"`
	Query           string   `json:"query"`
	Answer          string   `json:"answer"`
	GoldAnswer      string   `json:"gold_answer"`
	ExpectedAnswer  string   `json:"expected_answer"`
	GroundTruth     string   `json:"ground_truth"`
	PIDs            []int    `json:"pids"`
	Passages        []string `json:"passages"`
	Contexts        []string `json:"contexts"`
	Evidence        []string `json:"evidence"`
	GoldDocIDs      []string `json:"gold_doc_ids"`
	GoldDocTitles   []string `json:"gold_doc_titles"`
	GoldFilenames   []string `json:"gold_filenames"`
	AID             int      `json:"aid"`
	DatasetFormat   string   `json:"dataset_format"`
	Format          string   `json:"format"`
	CropDomain      string   `json:"crop_domain"`
	Crop            string   `json:"crop"`
	AllowedCrops    []string `json:"allowed_crops"`
	ForbiddenCrops  []string `json:"forbidden_crops"`
	Unanswerable    *bool    `json:"unanswerable"`
	IsUnanswerable  *bool    `json:"is_unanswerable"`
	Answerable      *bool    `json:"answerable"`
	Answerability   string   `json:"answerability"`
	ExpectedNumbers []string `json:"expected_numbers"`
	Numbers         []string `json:"numbers"`
	ExpectedQuotes  []string `json:"expected_quotes"`
	Quotes          []string `json:"quotes"`
	PassageCrops    []string `json:"passage_crops"`
}

type rawDatasetEnvelope struct {
	DatasetID string            `json:"dataset_id"`
	Format    string            `json:"format"`
	Cases     []rawAgronomyCase `json:"cases"`
	Items     []rawAgronomyCase `json:"items"`
	QAPairs   []rawAgronomyCase `json:"qa_pairs"`
}

// ParseAgronomyBenchDataset parses SugarcaneLit, AgriLit, CropBridge, or Stats
// datasets from JSON array, JSON envelope object, or JSONL lines.
func ParseAgronomyBenchDataset(datasetID string, format string, payload []byte) ([]*types.QAPair, error) {
	trimmed := bytes.TrimSpace(payload)
	if len(trimmed) == 0 {
		return nil, errors.New("dataset payload is empty")
	}

	canonicalFormat := NormalizeAgronomyDatasetFormat(format)
	var rawCases []rawAgronomyCase

	if trimmed[0] == '[' {
		if err := json.Unmarshal(trimmed, &rawCases); err != nil {
			return nil, fmt.Errorf("failed to parse JSON array dataset: %w", err)
		}
	} else {
		// Try single JSON envelope object first; if that fails or has no cases, try JSONL.
		var env rawDatasetEnvelope
		if err := json.Unmarshal(trimmed, &env); err == nil && (len(env.Cases) > 0 || len(env.Items) > 0 || len(env.QAPairs) > 0) {
			if env.Format != "" && canonicalFormat == types.DatasetFormatDefault {
				canonicalFormat = NormalizeAgronomyDatasetFormat(env.Format)
			}
			switch {
			case len(env.Cases) > 0:
				rawCases = env.Cases
			case len(env.Items) > 0:
				rawCases = env.Items
			default:
				rawCases = env.QAPairs
			}
		} else {
			scanner := bufio.NewScanner(bytes.NewReader(trimmed))
			scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
			lineNum := 0
			for scanner.Scan() {
				lineNum++
				line := bytes.TrimSpace(scanner.Bytes())
				if len(line) == 0 {
					continue
				}
				var rc rawAgronomyCase
				if err := json.Unmarshal(line, &rc); err != nil {
					return nil, fmt.Errorf("failed to parse JSONL dataset at line %d: %w", lineNum, err)
				}
				rawCases = append(rawCases, rc)
			}
			if err := scanner.Err(); err != nil {
				return nil, fmt.Errorf("failed reading JSONL dataset: %w", err)
			}
		}
	}

	if len(rawCases) == 0 {
		return nil, errors.New("dataset contains zero QA cases")
	}

	pairs := make([]*types.QAPair, 0, len(rawCases))
	nextPID := 1
	for idx, rc := range rawCases {
		question := strings.TrimSpace(rc.Question)
		if question == "" {
			question = strings.TrimSpace(rc.Query)
		}
		if question == "" {
			return nil, fmt.Errorf("case at index %d is missing question/query", idx)
		}

		answer := strings.TrimSpace(rc.Answer)
		if answer == "" {
			answer = strings.TrimSpace(rc.ExpectedAnswer)
		}
		if answer == "" {
			answer = strings.TrimSpace(rc.GoldAnswer)
		}
		if answer == "" {
			answer = strings.TrimSpace(rc.GroundTruth)
		}

		passages := rc.Passages
		if len(passages) == 0 {
			passages = rc.Contexts
		}
		if len(passages) == 0 {
			passages = rc.Evidence
		}

		pids := rc.PIDs
		if len(pids) < len(passages) {
			pids = make([]int, len(passages))
			for j := range passages {
				pids[j] = nextPID
				nextPID++
			}
		}

		qid := rc.QID
		if qid == 0 {
			qid = idx + 1
		}
		caseID := strings.TrimSpace(rc.CaseID)
		if caseID == "" {
			caseID = strings.TrimSpace(rc.ItemID)
		}
		if caseID == "" && rc.ID != nil {
			caseID = fmt.Sprintf("%v", rc.ID)
		}
		if caseID == "" {
			caseID = fmt.Sprintf("%s-%03d", datasetID, qid)
		}

		caseFormat := canonicalFormat
		if rc.DatasetFormat != "" {
			caseFormat = NormalizeAgronomyDatasetFormat(rc.DatasetFormat)
		} else if rc.Format != "" {
			caseFormat = NormalizeAgronomyDatasetFormat(rc.Format)
		}

		cropDomain := strings.TrimSpace(rc.CropDomain)
		if cropDomain == "" {
			cropDomain = strings.TrimSpace(rc.Crop)
		}
		if cropDomain == "" && caseFormat == types.DatasetFormatSugarcaneLit {
			cropDomain = "sugarcane"
		}

		unanswerable := false
		if rc.Unanswerable != nil {
			unanswerable = *rc.Unanswerable
		} else if rc.IsUnanswerable != nil {
			unanswerable = *rc.IsUnanswerable
		} else if rc.Answerable != nil {
			unanswerable = !*rc.Answerable
		} else if strings.EqualFold(strings.TrimSpace(rc.Answerability), "unanswerable") {
			unanswerable = true
		}

		goldDocTitles := make([]string, 0, len(rc.GoldDocTitles)+len(rc.GoldFilenames))
		goldDocTitles = append(goldDocTitles, rc.GoldDocTitles...)
		goldDocTitles = append(goldDocTitles, rc.GoldFilenames...)

		expectedNumbers := rc.ExpectedNumbers
		if len(expectedNumbers) == 0 {
			expectedNumbers = rc.Numbers
		}
		expectedQuotes := rc.ExpectedQuotes
		if len(expectedQuotes) == 0 {
			expectedQuotes = rc.Quotes
		}

		pairs = append(pairs, &types.QAPair{
			QID:             qid,
			Question:        question,
			PIDs:            pids,
			Passages:        passages,
			AID:             rc.AID,
			Answer:          answer,
			CaseID:          caseID,
			DatasetFormat:   caseFormat,
			CropDomain:      cropDomain,
			AllowedCrops:    rc.AllowedCrops,
			ForbiddenCrops:  rc.ForbiddenCrops,
			Unanswerable:    unanswerable,
			ExpectedNumbers: expectedNumbers,
			ExpectedQuotes:  expectedQuotes,
			PassageCrops:    rc.PassageCrops,
			GoldDocIDs:      rc.GoldDocIDs,
			GoldDocTitles:   goldDocTitles,
		})
	}
	return pairs, nil
}

func importedDatasetKey(ctx context.Context, datasetID string) string {
	var tenantID uint64
	if ctx != nil {
		if tid, ok := types.TenantIDFromContext(ctx); ok {
			tenantID = tid
		}
	}
	return fmt.Sprintf("%d:%s", tenantID, strings.TrimSpace(datasetID))
}

func (d *DatasetService) datasetDiskPath(ctx context.Context, datasetID string) string {
	if strings.TrimSpace(d.storageDir) == "" {
		return ""
	}
	var tenantID uint64
	if ctx != nil {
		if tid, ok := types.TenantIDFromContext(ctx); ok {
			tenantID = tid
		}
	}
	sum := sha256.Sum256([]byte(strings.TrimSpace(datasetID)))
	return filepath.Join(d.storageDir, fmt.Sprintf("tenant_%d_%s.json", tenantID, hex.EncodeToString(sum[:16])))
}

// ImportDataset parses and registers an Agronomy Bench dataset under tenant-scoped datasetID.
func (d *DatasetService) ImportDataset(ctx context.Context, datasetID string, format string, payload []byte) ([]*types.QAPair, error) {
	datasetID = strings.TrimSpace(datasetID)
	if datasetID == "" {
		return nil, apperrors.NewBadRequestError("dataset_id is required")
	}
	pairs, err := ParseAgronomyBenchDataset(datasetID, format, payload)
	if err != nil {
		return nil, apperrors.NewBadRequestError(err.Error())
	}
	key := importedDatasetKey(ctx, datasetID)
	d.mu.Lock()
	if d.imported == nil {
		d.imported = make(map[string][]*types.QAPair)
	}
	d.imported[key] = pairs
	diskPath := d.datasetDiskPath(ctx, datasetID)
	if diskPath != "" {
		if err := os.MkdirAll(filepath.Dir(diskPath), 0o755); err == nil {
			if raw, mErr := json.Marshal(pairs); mErr == nil {
				if tmp, tErr := os.CreateTemp(filepath.Dir(diskPath), "dataset-*.tmp"); tErr == nil {
					tmpName := tmp.Name()
					_, wErr := tmp.Write(raw)
					cErr := tmp.Close()
					if wErr == nil && cErr == nil {
						_ = os.Chmod(tmpName, 0o600)
						_ = os.Rename(tmpName, diskPath)
					} else {
						_ = os.Remove(tmpName)
					}
				}
			}
		}
	}
	d.mu.Unlock()
	logger.Infof(ctx, "Imported Agronomy Bench dataset %s (format=%s) with %d cases", datasetID, NormalizeAgronomyDatasetFormat(format), len(pairs))
	return pairs, nil
}

// GetDatasetByID retrieves QA pairs from dataset by tenant-scoped ID.
func (d *DatasetService) GetDatasetByID(ctx context.Context, datasetID string) ([]*types.QAPair, error) {
	logger.Info(ctx, "Start getting dataset by ID")
	logger.Infof(ctx, "Getting dataset with ID: %s", datasetID)

	trimmedID := strings.TrimSpace(datasetID)
	key := importedDatasetKey(ctx, trimmedID)

	d.mu.RLock()
	if pairs, ok := d.imported[key]; ok && len(pairs) > 0 {
		cloned := make([]*types.QAPair, len(pairs))
		copy(cloned, pairs)
		d.mu.RUnlock()
		return cloned, nil
	}
	d.mu.RUnlock()

	if diskPath := d.datasetDiskPath(ctx, trimmedID); diskPath != "" && trimmedID != "" {
		if raw, rErr := os.ReadFile(diskPath); rErr == nil {
			var persisted []*types.QAPair
			if json.Unmarshal(raw, &persisted) == nil && len(persisted) > 0 {
				d.mu.Lock()
				if d.imported == nil {
					d.imported = make(map[string][]*types.QAPair)
				}
				d.imported[key] = persisted
				d.mu.Unlock()
				cloned := make([]*types.QAPair, len(persisted))
				copy(cloned, persisted)
				return cloned, nil
			}
		}
	}

	if trimmedID != "" && !strings.EqualFold(trimmedID, "default") {
		return nil, apperrors.NewNotFoundError(fmt.Sprintf("dataset %q not found for tenant", trimmedID))
	}

	dataDir := strings.TrimSpace(d.defaultDataDir)
	if dataDir == "" {
		dataDir = "./dataset/samples"
	}
	ds, err := loadDefaultDataset(dataDir)
	if err != nil {
		return nil, err
	}
	ds.PrintStats(ctx)
	qaPairs := ds.Iterate()

	logger.Infof(ctx, "Retrieved %d QA pairs from dataset", len(qaPairs))
	return qaPairs, nil
}

// DefaultDataset loads and initializes the default dataset from parquet files without panicking.
func DefaultDataset() dataset {
	ds, err := loadDefaultDataset("./dataset/samples")
	if err != nil {
		logger.Warnf(context.Background(), "DefaultDataset failed to load parquet samples: %v", err)
		return dataset{
			queries: make(map[int64]string),
			corpus:  make(map[int64]string),
			answers: make(map[int64]string),
			qrels:   make(map[int64][]int64),
			qas:     make(map[int64]int64),
		}
	}
	return ds
}

func loadDefaultDataset(datasetDir string) (dataset, error) {
	wrapLoadErr := func(part string, err error) (dataset, error) {
		if errors.Is(err, os.ErrNotExist) {
			return dataset{}, apperrors.NewNotFoundError(fmt.Sprintf("default dataset %s not found: %v", part, err))
		}
		return dataset{}, fmt.Errorf("failed to load default dataset %s: %w", part, err)
	}

	queries, err := loadParquet[TextInfo](filepath.Join(datasetDir, "queries.parquet"))
	if err != nil {
		return wrapLoadErr("queries.parquet", err)
	}
	corpus, err := loadParquet[TextInfo](filepath.Join(datasetDir, "corpus.parquet"))
	if err != nil {
		return wrapLoadErr("corpus.parquet", err)
	}
	answers, err := loadParquet[TextInfo](filepath.Join(datasetDir, "answers.parquet"))
	if err != nil {
		return wrapLoadErr("answers.parquet", err)
	}
	qrels, err := loadParquet[RelsInfo](filepath.Join(datasetDir, "qrels.parquet"))
	if err != nil {
		return wrapLoadErr("qrels.parquet", err)
	}
	qas, err := loadParquet[QaInfo](filepath.Join(datasetDir, "qas.parquet"))
	if err != nil {
		return wrapLoadErr("qas.parquet", err)
	}

	res := dataset{
		queries: make(map[int64]string),  // qid -> question text
		corpus:  make(map[int64]string),  // pid -> passage text
		answers: make(map[int64]string),  // aid -> answer text
		qrels:   make(map[int64][]int64), // qid -> list of pid
		qas:     make(map[int64]int64),   // qid -> aid
	}
	for _, qi := range queries {
		res.queries[qi.ID] = qi.Text
	}
	for _, ci := range corpus {
		res.corpus[ci.ID] = ci.Text
	}
	for _, ai := range answers {
		res.answers[ai.ID] = ai.Text
	}
	for _, ri := range qrels {
		res.qrels[ri.QID] = append(res.qrels[ri.QID], ri.PID)
	}
	for _, qi := range qas {
		res.qas[qi.QID] = qi.AID
	}
	return res, nil
}

// dataset represents the in-memory dataset structure
type dataset struct {
	queries map[int64]string  // qid -> question text
	corpus  map[int64]string  // pid -> passage text
	answers map[int64]string  // aid -> answer text
	qrels   map[int64][]int64 // qid -> list of related pids
	qas     map[int64]int64   // qid -> aid
}

// Iterate generates QA pairs from the dataset
func (d *dataset) Iterate() []*types.QAPair {
	var pairs []*types.QAPair

	for qid, question := range d.queries {
		// Get answer info
		aid, hasAnswer := d.qas[qid]
		answer := ""
		if hasAnswer {
			answer = d.answers[aid]
		}

		// Get related passages
		pids := d.qrels[qid]
		var pidStr []int
		for _, pid := range pids {
			pidStr = append(pidStr, int(pid))
		}
		var passages []string
		for _, pid := range pids {
			passages = append(passages, d.corpus[pid])
		}

		pairs = append(pairs, &types.QAPair{
			QID:      int(qid),
			Question: question,
			PIDs:     pidStr,
			Passages: passages,
			AID:      int(aid),
			Answer:   answer,
		})
	}

	return pairs
}

// GetContextForQID retrieves context passages for a given question ID
func (d *dataset) GetContextForQID(qid int64) ([]string, error) {
	pids, ok := d.qrels[qid]
	if !ok {
		return nil, errors.New("question ID not found")
	}

	var contextParts []string
	for _, pid := range pids {
		if text, exists := d.corpus[pid]; exists {
			contextParts = append(contextParts, text)
		}
	}

	return contextParts, nil
}

// PrintStats prints dataset statistics to the logger
func (d *dataset) PrintStats(ctx context.Context) {
	logger.Infof(ctx, "QA System Dataset Info:")
	logger.Infof(ctx, "Questions: %d", len(d.queries))
	logger.Infof(ctx, "Passages: %d", len(d.corpus))
	logger.Infof(ctx, "Answers: %d", len(d.answers))
	logger.Infof(ctx, "Q-P Relations: %d", len(d.qrels))
	logger.Infof(ctx, "Q-A Relations: %d", len(d.qas))
}

// loadParquet loads data from a parquet file into a slice of type T
func loadParquet[T any](filename string) ([]T, error) {
	file, err := os.Open(filename)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	reader := parquet.NewReader(file)
	defer reader.Close()

	var records []T
	for {
		var record T
		err := reader.Read(&record)
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, err
		}
		records = append(records, record)
	}
	return records, nil
}
