package service

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type blockedAPIKeyTouchRepo struct {
	interfaces.TenantAPIKeyRepository
	calls   atomic.Int32
	started chan struct{}
	release chan struct{}
	done    chan struct{}
}

func (r *blockedAPIKeyTouchRepo) UpdateAPIKeyLastUsed(context.Context, uint64, time.Time) error {
	r.calls.Add(1)
	select {
	case r.started <- struct{}{}:
	default:
	}
	<-r.release
	r.done <- struct{}{}
	return nil
}

func TestTenantAPIKeyServiceConcurrentTouchClaimsOneWindow(t *testing.T) {
	repo := &blockedAPIKeyTouchRepo{started: make(chan struct{}, 128), release: make(chan struct{}), done: make(chan struct{}, 128)}
	svc := &tenantAPIKeyService{repo: repo}
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 128; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); <-start; svc.touchAPIKeyLastUsedAsync(42) }()
	}
	close(start)
	wg.Wait()
	select {
	case <-repo.started:
	case <-time.After(time.Second):
		t.Fatal("touch was never scheduled")
	}
	// All callers have completed their atomic claim before releasing the DB.
	close(repo.release)
	select {
	case <-repo.done:
	case <-time.After(time.Second):
		t.Fatal("touch did not complete")
	}
	require.EqualValues(t, 1, repo.calls.Load())
}
