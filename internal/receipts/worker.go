package receipts

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	ordersv1 "github.com/DanielMino19/retail-pos/gen/orders/v1"
	"github.com/DanielMino19/retail-pos/internal/events"
)

// RawEvent is an outbox row as seen by the consumer.
type RawEvent struct {
	ID      int64
	Type    string
	Payload []byte
}

// Source is where events come from (the orders outbox).
type Source interface {
	Fetch(ctx context.Context, limit int) ([]RawEvent, error)
	Ack(ctx context.Context, ids []int64) error
}

// Sink is where receipts go.
type Sink interface {
	Save(ctx context.Context, orderID string, r Receipt) error
}

// Worker polls the outbox, renders receipts and acknowledges processed events.
type Worker struct {
	src   Source
	sink  Sink
	log   *slog.Logger
	batch int
}

func NewWorker(src Source, sink Sink, log *slog.Logger) *Worker {
	return &Worker{src: src, sink: sink, log: log, batch: 50}
}

// Run polls every interval until ctx is cancelled. Errors are logged and the
// next tick retries: the outbox keeps the events until they are acknowledged.
func (w *Worker) Run(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if n, err := w.ProcessOnce(ctx); err != nil {
			w.log.Warn("outbox poll failed", "err", err)
		} else if n > 0 {
			w.log.Info("receipts rendered", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// ProcessOnce handles one batch and returns how many events were acknowledged.
//
// Ordering of steps is what gives at-least-once semantics: save first, ack
// after. A crash between the two replays the event, and Save is idempotent.
// An event that cannot be processed stops the batch (so it is retried) but
// events already done are still acknowledged.
func (w *Worker) ProcessOnce(ctx context.Context) (int, error) {
	evs, err := w.src.Fetch(ctx, w.batch)
	if err != nil {
		return 0, fmt.Errorf("fetch: %w", err)
	}
	var done []int64
	var procErr error
	for _, ev := range evs {
		if procErr = w.handle(ctx, ev); procErr != nil {
			procErr = fmt.Errorf("event %d: %w", ev.ID, procErr)
			break
		}
		done = append(done, ev.ID)
	}
	if len(done) > 0 {
		if err := w.src.Ack(ctx, done); err != nil {
			return 0, fmt.Errorf("ack: %w", err)
		}
	}
	return len(done), procErr
}

func (w *Worker) handle(ctx context.Context, ev RawEvent) error {
	if ev.Type != events.TypeOrderPaid {
		return nil // not ours: acknowledge and move on
	}
	var paid events.OrderPaid
	if err := json.Unmarshal(ev.Payload, &paid); err != nil {
		// A malformed event will never succeed; log and skip so it cannot block the queue.
		w.log.Error("skipping malformed event", "id", ev.ID, "err", err)
		return nil
	}
	return w.sink.Save(ctx, paid.OrderID, Render(paid))
}

// GRPCSource implements Source on top of the orders OutboxService.
type GRPCSource struct {
	client ordersv1.OutboxServiceClient
}

func NewGRPCSource(c ordersv1.OutboxServiceClient) *GRPCSource { return &GRPCSource{client: c} }

func (g *GRPCSource) Fetch(ctx context.Context, limit int) ([]RawEvent, error) {
	resp, err := g.client.FetchPendingEvents(ctx, &ordersv1.FetchPendingEventsRequest{Limit: int32(limit)})
	if err != nil {
		return nil, err
	}
	out := make([]RawEvent, len(resp.Events))
	for i, e := range resp.Events {
		out[i] = RawEvent{ID: e.Id, Type: e.EventType, Payload: e.Payload}
	}
	return out, nil
}

func (g *GRPCSource) Ack(ctx context.Context, ids []int64) error {
	_, err := g.client.AckEvents(ctx, &ordersv1.AckEventsRequest{Ids: ids})
	return err
}
