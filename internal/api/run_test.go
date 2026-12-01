package api

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/TTKK-TK/QueueWeave/queue"
)

func TestSharedWorkloadAndDistinctPolicies(t *testing.T) {
	result, err := Run(context.Background(), "preview", []byte(`{"experiment":{"servers_a":1,"servers_b":2}}`))
	if err != nil {
		t.Fatal(err)
	}
	p := result.(previewResult)
	if p.Baseline.Summary.Total == 0 || len(p.Scenario.Jobs) != p.Baseline.Summary.Total || p.Baseline.Summary.Total != p.Candidate.Summary.Total {
		t.Fatal("demand changed")
	}
	if p.Baseline.Servers != 1 || p.Candidate.Servers != 2 {
		t.Fatal("capacity was not applied")
	}
	for i, a := range p.Baseline.Outcomes {
		b := p.Candidate.Outcomes[i]
		if a.ID != b.ID || a.ArrivalMS != b.ArrivalMS || a.ServiceMS != b.ServiceMS {
			t.Fatal("unpaired input")
		}
	}
}
func TestScenarioRoundTripAndValidation(t *testing.T) {
	ctx := context.Background()
	value, err := Run(ctx, "generate", []byte(`{"seed":44}`))
	if err != nil {
		t.Fatal(err)
	}
	input, _ := json.Marshal(value)
	out, err := Run(ctx, "simulate", input)
	if err != nil {
		t.Fatal(err)
	}
	if out.(queue.Result).Summary.Total == 0 {
		t.Fatal("empty test sample")
	}
	for _, bad := range []string{`{"unexpected":true}`, `{} {}`, `not-json`} {
		if _, err := Run(ctx, "generate", []byte(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := Run(cancelled, "defaults", nil); err == nil {
		t.Fatal("ignored cancellation")
	}
}
