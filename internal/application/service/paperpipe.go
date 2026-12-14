package service

import (
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"mime/multipart"
	"path"
	"strings"

	werrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
)

func verifyPaperPipePDF(file *multipart.FileHeader, name string, metadata map[string]string) (string, string, error) {
	if strings.TrimSpace(metadata["paperpipe_canonical_id"]) == "" || !strings.EqualFold(path.Ext(name), ".pdf") {
		return "", "", werrors.NewBadRequestError("PaperPipe 需要有效的 paperpipe_canonical_id 和 PDF 文件")
	}
	f, err := file.Open()
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	// Keep the existing file_hash wire format while verifying the archive digest in one pass.
	legacy, strong := md5.New(), sha256.New()
	stream := io.TeeReader(f, io.MultiWriter(legacy, strong))
	var header [5]byte
	if _, err := io.ReadFull(stream, header[:]); err != nil || string(header[:]) != "%PDF-" {
		return "", "", werrors.NewBadRequestError("PaperPipe 文件缺少 PDF 文件头")
	}
	if _, err := io.Copy(io.Discard, stream); err != nil {
		return "", "", err
	}
	digest := hex.EncodeToString(strong.Sum(nil))
	if !strings.EqualFold(metadata["paperpipe_sha256"], digest) {
		return "", "", werrors.NewBadRequestError("paperpipe_sha256 与上传内容不符")
	}
	return hex.EncodeToString(legacy.Sum(nil)), digest, nil
}

func paperPipeDOI(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	for _, prefix := range []string{
		"doi:", "urn:doi:", "https://doi.org/", "http://doi.org/",
		"https://dx.doi.org/", "http://dx.doi.org/", "https://www.doi.org/", "http://www.doi.org/",
	} {
		if rest, ok := strings.CutPrefix(s, prefix); ok {
			return strings.TrimSpace(rest)
		}
	}
	return s
}

func matchPaperPipeReplay(rows []*types.Knowledge, tenantID uint64, kbID, hash, digest string,
	size int64, doi string,
) (*types.Knowledge, error) {
	var inactive *types.Knowledge
	var conflict error
	for _, row := range rows {
		if row.TenantID != tenantID || row.KnowledgeBaseID != kbID || row.DeletedAt.Valid ||
			row.Type != "file" || !strings.EqualFold(row.FileType, "pdf") {
			continue
		}
		meta, err := row.Metadata.Map()
		if err != nil {
			return nil, err
		}
		sha, _ := meta["paperpipe_sha256"].(string)
		p0, _ := meta["p0_sha256"].(string)
		md5Match := strings.EqualFold(row.FileHash, hash)
		if md5Match || strings.EqualFold(sha, digest) || strings.EqualFold(p0, digest) {
			// A duplicate receipt must independently pass the sender's MD5 and size checks.
			if !md5Match || row.FileSize != size || (sha != "" && !strings.EqualFold(sha, digest)) ||
				(p0 != "" && !strings.EqualFold(p0, digest)) {
				conflict = werrors.NewConflictError("PaperPipe 文件指纹不一致，需人工复核")
				continue
			}
			switch row.ParseStatus {
			case types.ParseStatusFailed, types.ParseStatusDeleting, types.ParseStatusCancelled:
				inactive = row
				continue
			}
			return row, types.NewDuplicateFileError(row)
		}
		existingDOI, _ := meta["doi"].(string)
		if doi != "" && paperPipeDOI(existingDOI) == doi {
			conflict = werrors.NewConflictError("PaperPipe 同一 DOI 对应不同文件，需人工复核")
		}
	}
	// A retry of a failed import must return its status, never enqueue another copy.
	if inactive != nil {
		return inactive, types.NewDuplicateFileError(inactive)
	}
	return nil, conflict
}
