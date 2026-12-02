package tools

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/Tencent/WeKnora/internal/cropcanon/quarantine"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type evidenceCollectionKey struct{}
type excludedDocumentsKey struct{}
type evidenceTargetsKey struct{}

func documentFingerprint(k *types.Knowledge) string {
	data, _ := json.Marshal(k)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func documentProofs(ctx context.Context, docs []*types.Knowledge) []types.DocumentSourceProof {
	if !collectEvidence(ctx) {
		return nil
	}
	proofs := make([]types.DocumentSourceProof, 0, len(docs))
	for _, k := range docs {
		if k != nil {
			proofs = append(proofs, types.DocumentSourceProof{KnowledgeID: k.ID, Fingerprint: documentFingerprint(k)})
		}
	}
	return proofs
}

func ValidateDocumentProof(ctx context.Context, targets types.SearchTargets, proof types.DocumentSourceProof, knowledge interfaces.KnowledgeService) error {
	k, err := authorizeKnowledgeInSearchTargets(ctx, targets, proof.KnowledgeID, knowledge)
	if err != nil {
		return err
	}
	if k.TenantID != targets.GetTenantIDForKB(k.KnowledgeBaseID) || documentFingerprint(k) != proof.Fingerprint {
		return fmt.Errorf("document metadata changed or is no longer accessible")
	}
	return checkDocumentQuality(ctx, k, nil)
}

func checkDocumentQuality(ctx context.Context, k *types.Knowledge, chunks []*types.Chunk) error {
	if types.AuditModeFromContext(ctx) {
		return nil
	}
	if k == nil || quarantine.EvaluateFromReadMetadata(k.GetMetadata()).ParseRisk {
		return fmt.Errorf("document is quarantined; authorized audit_mode is required")
	}
	for _, c := range chunks {
		if c != nil && c.TagID == types.DefaultParseRiskTagID {
			return fmt.Errorf("document contains quarantined chunks; authorized audit_mode is required")
		}
	}
	return nil
}

// Bound page/outline scans before retaining the next batch. Exceeding a limit
// is explicit; a partial document must not masquerade as a complete outline.
func checkDocumentScanBudget(chunks []*types.Chunk) error {
	if len(chunks) > 10000 {
		return fmt.Errorf("document scan exceeds 10000 chunks")
	}
	bytes := 0
	for _, c := range chunks {
		if c == nil {
			continue
		}
		bytes += len(c.Content) + len(c.ImageInfo) + len(c.ContextHeader)
		if bytes > 8<<20 {
			return fmt.Errorf("document scan exceeds 8 MiB")
		}
	}
	return nil
}

func WithEvidenceScope(ctx context.Context, targets types.SearchTargets) context.Context {
	return context.WithValue(ctx, evidenceTargetsKey{}, targets)
}

func ValidateComputedTable(ctx context.Context, targets types.SearchTargets, table *types.ComputedTableResult, knowledge interfaces.KnowledgeService) error {
	if table == nil {
		return fmt.Errorf("missing table source")
	}
	k, err := authorizeKnowledgeInSearchTargets(ctx, targets, table.KnowledgeID, knowledge)
	if err != nil {
		return err
	}
	if k.TenantID != targets.GetTenantIDForKB(k.KnowledgeBaseID) || k.KnowledgeBaseID != table.KnowledgeBaseID || k.FileHash != table.FileHash || !k.UpdatedAt.Equal(table.UpdatedAt) || (!types.AuditModeFromContext(ctx) && quarantine.EvaluateFromReadMetadata(k.GetMetadata()).ParseRisk) {
		return fmt.Errorf("table source changed or is no longer accessible")
	}
	return nil
}

func WithExcludedDocuments(ctx context.Context, ids []string) context.Context {
	return context.WithValue(ctx, excludedDocumentsKey{}, slices.Clone(ids))
}

// ValidateKnowledgeEvidence rechecks private suspension evidence BEFORE any
// saved tool body is replayed to the planning model. Snapshots are not leases
// on document access or quality; changed/deleted sources require a new turn.
func ValidateKnowledgeEvidence(ctx context.Context, targets types.SearchTargets, source *types.SearchResult,
	chunks interfaces.ChunkService, knowledge interfaces.KnowledgeService,
) error {
	if source == nil {
		return fmt.Errorf("missing source evidence")
	}
	c, err := authorizeChunkInSearchTargets(ctx, targets, source.ID, chunks, knowledge)
	if err != nil {
		return err
	}
	k, err := authorizeKnowledgeInSearchTargets(ctx, targets, c.KnowledgeID, knowledge)
	if err != nil {
		return err
	}
	if c.TenantID != targets.GetTenantIDForKB(c.KnowledgeBaseID) || k.TenantID != c.TenantID || c.KnowledgeID != source.KnowledgeID || c.KnowledgeBaseID != source.KnowledgeBaseID {
		return fmt.Errorf("source ownership changed")
	}
	if !types.AuditModeFromContext(ctx) && (c.TagID == types.DefaultParseRiskTagID || quarantine.EvaluateFromReadMetadata(k.GetMetadata()).ParseRisk) {
		return fmt.Errorf("source is quarantined")
	}
	if source.Metadata["source_type"] != "chunk_replay" && c.Content != source.Content {
		return fmt.Errorf("source content changed")
	}
	if source.Metadata["source_type"] == "chunk_replay" && source.Metadata["chunk_render_sha256"] == "" {
		return fmt.Errorf("missing replay fingerprint")
	}
	if hash := source.Metadata["chunk_render_sha256"]; hash != "" && hash != chunkRenderFingerprint(c) {
		return fmt.Errorf("source rendering metadata changed")
	}
	return nil
}

func chunkRenderFingerprint(c *types.Chunk) string {
	data, _ := json.Marshal([]interface{}{c.Content, c.ContextHeader, c.ImageInfo, c.SourceLocators})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func replayChunkEvidence(ctx context.Context, k *types.Knowledge, chunks []*types.Chunk) []*types.SearchResult {
	if !collectEvidence(ctx) {
		return nil
	}
	var refs []*types.SearchResult
	for _, c := range chunks {
		if c != nil {
			refs = append(refs, &types.SearchResult{ID: c.ID, KnowledgeID: k.ID, KnowledgeBaseID: k.KnowledgeBaseID, Metadata: map[string]string{"source_type": "chunk_replay", "chunk_render_sha256": chunkRenderFingerprint(c)}})
		}
	}
	return refs
}

func excludedDocument(ctx context.Context, id string) bool {
	ids, _ := ctx.Value(excludedDocumentsKey{}).([]string)
	return slices.Contains(ids, id)
}

// WithEvidenceCollection is set only by a verified Agent execution, not by
// model arguments. Ordinary tools/MCP responses do not duplicate raw sources.
func WithEvidenceCollection(ctx context.Context) context.Context {
	return context.WithValue(ctx, evidenceCollectionKey{}, true)
}

func collectEvidence(ctx context.Context) bool {
	enabled, _ := ctx.Value(evidenceCollectionKey{}).(bool)
	return enabled
}
