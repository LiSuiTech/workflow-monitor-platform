package biz

import (
	"testing"

	"workflow-monitor-platform/pkg/ports"
)

func TestValidateInferPlansRejectsAlgorithmModelIdentityConflict(t *testing.T) {
	plans := []ports.InferRequest{
		{ModelID: "model-a", AlgorithmIDs: []string{"shared-algorithm"}},
		{ModelID: "model-b", AlgorithmIDs: []string{"shared-algorithm"}},
	}
	if err := validateInferPlans(plans); err == nil {
		t.Fatal("same algorithm ID bound to two models must be rejected instead of overwriting merge results")
	}
}
