package sink

import (
	"context"
	"github.com/openilink/openilink-hub/internal/provider"
	"github.com/openilink/openilink-hub/internal/relay"
	"github.com/openilink/openilink-hub/internal/store"
)

// Delivery holds all context for delivering a message to a channel sink.
type Delivery struct {
	Context   context.Context // bot lifetime; nil preserves standalone sink callers
	BotDBID   string
	Provider  provider.Provider
	Channel   store.Channel
	Message   provider.InboundMessage
	Envelope  relay.Envelope
	SeqID     int64
	MsgType   string
	Content   string
	AIEnabled bool
	AIModel   string
	Tracer    *store.Tracer
	RootSpan  *store.SpanBuilder
}

func (d Delivery) context() context.Context {
	if d.Context != nil {
		return d.Context
	}
	return context.Background()
}

// Sink processes messages delivered to a channel.
type Sink interface {
	Name() string
	Handle(d Delivery)
}
