package approval

import (
	"context"
	"testing"
	"time"
)

func TestQueueKeepsTheModelsCallOrder(t *testing.T) {
	broker, queue, batch := NewBroker(), &ApprovalQueue{}, time.Now()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for _, arrival := range []int{2, 0, 1} {
		id := string(rune('a' + arrival))
		go func() { _, _ = broker.RequestApproval(WithCall(ctx, id, batch, arrival), Request{Tool: "shell"}) }()
		queue.enqueue(<-broker.Requests())
	}
	var got string
	for _, item := range queue.Snapshot() {
		got += item.Pending.CallID
	}
	if got != "abc" {
		t.Fatalf("queue order = %q, want abc", got)
	}
}
