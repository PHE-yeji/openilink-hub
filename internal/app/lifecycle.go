package app

import "context"

func (d *Dispatcher) beginWork() (context.Context, bool) {
	d.lifetimeMu.Lock()
	defer d.lifetimeMu.Unlock()
	if d.stopping {
		return nil, false
	}
	if d.lifetime == nil {
		d.lifetime, d.cancel = context.WithCancel(context.Background())
	}
	d.work.Add(1)
	return d.lifetime, true
}

// Close cancels callbacks and delayed retries and joins all database writers.
// It is safe to call repeatedly and must precede closing the dispatcher's store.
func (d *Dispatcher) Close() {
	d.lifetimeMu.Lock()
	d.stopping = true
	if d.cancel != nil {
		d.cancel()
	}
	d.lifetimeMu.Unlock()
	d.work.Wait()
	if d.Client != nil {
		d.Client.CloseIdleConnections()
	}
}
