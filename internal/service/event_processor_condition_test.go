package service

import (
	"testing"

	"github.com/mormm/boxing/internal/platform/logger"
)

// TestEventProcessorRoutesCondition: a pending 'condition' event routes to the
// wired ConditionService — proven by the decision-log row it writes for the
// boxer. This is the seam the worker relies on to drive AI condition ticks.
func TestEventProcessorRoutesCondition(t *testing.T) {
	h := buildConditionService(t)
	lg := logger.New("ep_cond_test")
	p := NewEventProcessor(h.es, h.boxer, nil, nil, nil, *lg)
	p.SetConditionService(h.svc)

	ev := h.seedConditionEvent(h.aiID)
	if err := p.ProcessScheduledEvent(h.ctx, ev); err != nil {
		t.Fatalf("ProcessScheduledEvent: %v", err)
	}
	if n := h.countDecisionRows(h.aiID, "condition"); n < 1 {
		t.Fatalf("condition event did not route to ConditionService (rows=%d)", n)
	}
}

// TestEventProcessorConditionNotInitialized: without a wired ConditionService a
// 'condition' event must be an error (not a silent no-op), so a misconfigured
// worker fails loudly rather than dropping AI decisions.
func TestEventProcessorConditionNotInitialized(t *testing.T) {
	h := buildConditionService(t)
	lg := logger.New("ep_cond_test")
	p := NewEventProcessor(h.es, h.boxer, nil, nil, nil, *lg) // no SetConditionService

	ev := h.seedConditionEvent(h.aiID)
	if err := p.ProcessScheduledEvent(h.ctx, ev); err == nil {
		t.Fatal("expected an error when condition service is not initialized")
	}
}
