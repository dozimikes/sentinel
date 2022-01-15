package edgefsm_test

import (
	"context"
	"sync"
	"testing"
	"time"

	edgefsm "github.com/survetic/sentinel/internal/edge"
	api "github.com/survetic/sentinel/pkg/api"
)

func TestStateMachine_Transitions(t *testing.T) {
	cfg := edgefsm.Config{
		InitialState:  edgefsm.StateConnected,
		HeartbeatTol:  10 * time.Millisecond,
		DegradedAfter: 2,
	}
	fsm := edgefsm.New(cfg, nil, nil)
	ctx := context.Background()

	if fsm.State() != edgefsm.StateConnected {
		t.Fatalf("expected initial StateConnected, got %v", fsm.State())
	}

	actions := fsm.Fire(ctx, edgefsm.TriggerHeartbeatLate)
	if len(actions) != 0 {
		t.Errorf("expected 0 actions on first late heartbeat, got %d", len(actions))
	}

	actions = fsm.Fire(ctx, edgefsm.TriggerHeartbeatLate)
	if fsm.State() != edgefsm.StateDegraded {
		t.Fatalf("expected StateDegraded after 2 missed heartbeats, got %v", fsm.State())
	}

	actions = fsm.Fire(ctx, edgefsm.TriggerHeartbeatOK)
	if fsm.State() != edgefsm.StateConnected {
		t.Fatalf("expected StateConnected after HeartbeatOK, got %v", fsm.State())
	}
	_ = actions
}

func TestStateMachine_ConcurrentNoDeadlock(t *testing.T) {
	cfg := edgefsm.Config{InitialState: edgefsm.StateConnected}
	fsm := edgefsm.New(cfg, nil, nil)
	ctx := context.Background()

	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			fsm.Fire(ctx, edgefsm.TriggerHeartbeatOK)
			fsm.Fire(ctx, edgefsm.TriggerHeartbeatLate)
		}()
		go func() {
			defer wg.Done()
			fsm.AllowEventClass(api.ClassB, "")
			fsm.AutonomyScope()
		}()
	}
	wg.Wait()
}
