package service

import (
	"context"
	"errors"

	"github.com/Tencent/WeKnora/internal/types"
)

// This lock coordinates requests in one API process only.
var paperPipeLocks = newKeyedMutex()

type paperPipeCandidateReader interface {
	ListPaperPipeCandidates(ctx context.Context, tenantID uint64, kbID, md5Hash, sha256Hash, doi string) ([]*types.Knowledge, error)
}

func (s *knowledgeService) checkPaperPipeReplay(ctx context.Context, tenantID uint64, kbID, hash, digest string,
	size int64, rawDOI string,
) (*types.Knowledge, error) {
	reader, ok := s.repo.(paperPipeCandidateReader)
	if !ok {
		return nil, errors.New("knowledge repository does not support PaperPipe duplicate checks")
	}
	doi := paperPipeDOI(rawDOI)
	rows, err := reader.ListPaperPipeCandidates(ctx, tenantID, kbID, hash, digest, doi)
	if err != nil {
		return nil, err
	}
	return matchPaperPipeReplay(rows, tenantID, kbID, hash, digest, size, doi)
}
