package receipts

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"testing"
)

type fakeSource struct {
	pending []RawEvent
	acked   []int64
}

func (s *fakeSource) Fetch(context.Context, int) ([]RawEvent, error) { return s.pending, nil }
func (s *fakeSource) Ack(_ context.Context, ids []int64) error {
	s.acked = append(s.acked, ids...)
	return nil
}

type fakeSink struct {
	saved   map[string]Receipt
	failFor string
}

func (s *fakeSink) Save(_ context.Context, id string, r Receipt) error {
	if id == s.failFor {
		return errors.New("db down")
	}
	s.saved[id] = r
	return nil
}

func paidEvent(t *testing.T, id int64, orderID string) RawEvent {
	t.Helper()
	e := sampleEvent()
	e.OrderID = orderID
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	return RawEvent{ID: id, Type: "order.paid", Payload: b}
}

func TestProcessOnce(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	tests := []struct {
		name      string
		events    func(t *testing.T) []RawEvent
		failFor   string
		wantAcked []int64
		wantSaved int
		wantErr   bool
	}{
		{
			name:      "renders and acks paid events",
			events:    func(t *testing.T) []RawEvent { return []RawEvent{paidEvent(t, 1, "o1"), paidEvent(t, 2, "o2")} },
			wantAcked: []int64{1, 2}, wantSaved: 2,
		},
		{
			name:      "unknown event types are acked and ignored",
			events:    func(*testing.T) []RawEvent { return []RawEvent{{ID: 7, Type: "something.else"}} },
			wantAcked: []int64{7}, wantSaved: 0,
		},
		{
			name:      "malformed payload is skipped, not blocking",
			events:    func(*testing.T) []RawEvent { return []RawEvent{{ID: 3, Type: "order.paid", Payload: []byte("{")}} },
			wantAcked: []int64{3}, wantSaved: 0,
		},
		{
			name: "failure stops the batch; earlier events are still acked",
			events: func(t *testing.T) []RawEvent {
				return []RawEvent{paidEvent(t, 1, "o1"), paidEvent(t, 2, "boom"), paidEvent(t, 3, "o3")}
			},
			failFor:   "boom",
			wantAcked: []int64{1}, wantSaved: 1, wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := &fakeSource{pending: tt.events(t)}
			sink := &fakeSink{saved: map[string]Receipt{}, failFor: tt.failFor}
			_, err := NewWorker(src, sink, log).ProcessOnce(context.Background())
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if len(src.acked) != len(tt.wantAcked) {
				t.Fatalf("acked %v, want %v", src.acked, tt.wantAcked)
			}
			for i := range src.acked {
				if src.acked[i] != tt.wantAcked[i] {
					t.Fatalf("acked %v, want %v", src.acked, tt.wantAcked)
				}
			}
			if len(sink.saved) != tt.wantSaved {
				t.Fatalf("saved %d, want %d", len(sink.saved), tt.wantSaved)
			}
		})
	}
}
