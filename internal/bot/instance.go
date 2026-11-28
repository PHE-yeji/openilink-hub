package bot

import (
	"context"
	"sync"

	"github.com/openilink/openilink-hub/internal/provider"
)

// Instance wraps a provider with its lifecycle.
type Instance struct {
	DBID      string
	UserID    string
	Provider  provider.Provider
	AIEnabled bool
	AIModel   string
	cancel    context.CancelFunc
	ctx       context.Context
	workMu    sync.Mutex
	work      sync.WaitGroup
	stopping  bool
}

func NewInstance(dbID string, p provider.Provider) *Instance {
	return newInstance(context.Background(), dbID, p)
}

func newInstance(parent context.Context, dbID string, p provider.Provider) *Instance {
	ctx, cancel := context.WithCancel(parent)
	return &Instance{DBID: dbID, Provider: p, ctx: ctx, cancel: cancel}
}

func (i *Instance) context() context.Context {
	if i.ctx != nil {
		return i.ctx
	}
	return context.Background()
}

func (i *Instance) beginWork() bool {
	i.workMu.Lock()
	defer i.workMu.Unlock()
	if i.stopping {
		return false
	}
	i.work.Add(1)
	return true
}

func (i *Instance) goWork(run func()) bool {
	if !i.beginWork() {
		return false
	}
	go func() { defer i.work.Done(); run() }()
	return true
}

func (i *Instance) Status() string { return i.Provider.Status() }

func (i *Instance) Send(ctx context.Context, msg provider.OutboundMessage) (string, error) {
	return i.Provider.Send(ctx, msg)
}

func (i *Instance) Stop() {
	i.workMu.Lock()
	i.stopping = true
	if i.cancel != nil {
		i.cancel()
	}
	i.workMu.Unlock()
	i.Provider.Stop()
	i.work.Wait()
}
