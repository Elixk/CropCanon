package bookdistill

import (
	"context"
	"os"
	"path/filepath"
	"time"
)

// OS locks serialize separate Distiller instances and processes. The lock
// file is deliberately retained: unlinking a locked inode permits two owners.
func lockCheckpoint(ctx context.Context, path string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	for {
		if err := ctx.Err(); err != nil {
			file.Close()
			return nil, err
		}
		locked, err := tryCheckpointLock(file)
		if err != nil {
			file.Close()
			return nil, err
		}
		if locked {
			return func() { file.Close() }, nil
		}
		select {
		case <-ctx.Done():
			file.Close()
			return nil, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}
