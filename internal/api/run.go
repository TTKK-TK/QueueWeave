// Package api provides the same serialized contract to the CLI and the web worker.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/TTKK-TK/QueueWeave/queue"
)

const MaxInput = 32 << 20

type previewRequest struct {
	Experiment queue.ExperimentConfig `json:"experiment"`
	Scenario   *queue.Scenario        `json:"scenario,omitempty"`
}

type previewResult struct {
	Scenario  queue.Scenario `json:"scenario"`
	Baseline  queue.Result   `json:"baseline"`
	Candidate queue.Result   `json:"candidate"`
}

func generate(ctx context.Context, cfg queue.ExperimentConfig) (queue.Scenario, error) {
	jobs, err := queue.GenerateWorkload(ctx, cfg.Workload, cfg.Seed)
	if err != nil {
		return queue.Scenario{}, err
	}
	return queue.Scenario{Name: "午间服务台", HorizonMS: cfg.Workload.HorizonMS, Servers: cfg.ServersA,
		Policy: cfg.PolicyA, Jobs: jobs, LogLimit: len(jobs) * 3}, nil
}

func decode(data []byte, dest any) error {
	if len(data) > MaxInput {
		return errors.New("input exceeds 32 MiB")
	}
	if b := bytes.TrimSpace(data); len(b) == 0 || b[0] != '{' {
		return errors.New("expected a JSON object")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dest); err != nil {
		return fmt.Errorf("invalid input: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("expected one JSON document")
	}
	return nil
}

func Run(ctx context.Context, operation string, data []byte) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch operation {
	case "defaults":
		return queue.DefaultExperiment(), nil
	case "shifts":
		var input queue.ShiftScenario
		if err := decode(data, &input); err != nil {
			return nil, err
		}
		return queue.SimulateShifts(ctx, input)
	case "plan":
		cfg := queue.DefaultPlan()
		if len(bytes.TrimSpace(data)) > 0 {
			if err := decode(data, &cfg); err != nil {
				return nil, err
			}
		}
		return queue.PlanCapacity(ctx, cfg)
	case "jobs-csv":
		var in struct {
			CSV       string `json:"csv"`
			HorizonMS int64  `json:"horizon_ms"`
		}
		if err := decode(data, &in); err != nil {
			return nil, err
		}
		jobs, err := queue.ReadJobsCSV(strings.NewReader(in.CSV))
		if err != nil {
			return nil, err
		}
		scenario := queue.Scenario{Name: "Imported tickets", HorizonMS: in.HorizonMS, Servers: 1, Policy: queue.PolicyFIFO, Jobs: jobs}
		if err := queue.Validate(scenario); err != nil {
			return nil, err
		}
		return scenario, nil
	case "outcomes-csv":
		var result queue.Result
		if err := decode(data, &result); err != nil {
			return nil, err
		}
		var csv bytes.Buffer
		if err := queue.WriteOutcomesCSV(&csv, result); err != nil {
			return nil, err
		}
		return csv.String(), nil
	case "experiment", "generate":
		cfg := queue.DefaultExperiment()
		if len(bytes.TrimSpace(data)) > 0 {
			if err := decode(data, &cfg); err != nil {
				return nil, err
			}
		}
		if operation == "generate" {
			return generate(ctx, cfg)
		}
		return queue.RunExperiment(ctx, cfg)
	case "preview":
		request := previewRequest{Experiment: queue.DefaultExperiment()}
		if len(bytes.TrimSpace(data)) > 0 {
			if err := decode(data, &request); err != nil {
				return nil, err
			}
		}
		cfg := request.Experiment
		var scenario queue.Scenario
		var err error
		if request.Scenario != nil {
			scenario = *request.Scenario
		} else {
			scenario, err = generate(ctx, cfg)
		}
		if err != nil {
			return nil, err
		}
		// The interactive replay keeps every transition. The CLI simulator supports larger inputs.
		if len(scenario.Jobs) > 10000 {
			return nil, errors.New("interactive replay is limited to 10000 jobs; use simulate for larger inputs")
		}
		scenario.Servers = cfg.ServersA
		scenario.Policy = cfg.PolicyA
		scenario.LogLimit = len(scenario.Jobs) * 3
		a, err := queue.Simulate(scenario)
		if err != nil {
			return nil, err
		}
		other := scenario
		other.Servers = cfg.ServersB
		other.Policy = cfg.PolicyB
		b, err := queue.Simulate(other)
		if err != nil {
			return nil, err
		}
		return previewResult{Scenario: scenario, Baseline: a, Candidate: b}, nil
	case "simulate":
		var scenario queue.Scenario
		if err := decode(data, &scenario); err != nil {
			return nil, err
		}
		return queue.Simulate(scenario)
	default:
		return nil, fmt.Errorf("unknown operation %q", operation)
	}
}
