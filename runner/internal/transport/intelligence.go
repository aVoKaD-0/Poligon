package transport

import (
	"context"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/poligon/runner/contracts"
	pb "github.com/poligon/runner/contracts/intelligencev1"
	"github.com/poligon/runner/internal/execution"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type Intelligence struct {
	RPC     pb.IntelligenceServiceClient
	Token   string
	Timeout time.Duration
	Schema  *jsonschema.Schema
}

type simulation struct {
	*Intelligence
	scope execution.Scope
	id    string
	step  uint32
}

func (i *Intelligence) Ready(ctx context.Context) bool {
	// Authorization precedes validation. An empty request cannot close a simulation.
	_, err := i.RPC.CloseSimulation(providerAuth(ctx, i.Token), &pb.CloseSimulationRequest{})
	return status.Code(err) == codes.InvalidArgument
}

func (i *Intelligence) Open(ctx context.Context, in execution.SimulationInput) (execution.Simulator, error) {
	var definition struct {
		Version        int    `json:"schema_version"`
		Capability     string `json:"capability_version"`
		Mode           string `json:"mode"`
		ScenarioSource string `json:"scenario_source"`
		ScenarioSchema int    `json:"scenario_schema_version"`
	}
	var facts map[string]json.RawMessage
	if !in.Scope.Valid() || in.Modality != "text" || in.Seed < -9007199254740991 || in.Seed > 9007199254740991 ||
		json.Unmarshal(in.Definition, &definition) != nil || definition.Version != 1 || definition.Mode != "scripted" ||
		definition.Capability != "text.v1" || definition.ScenarioSource != "client_known_facts.intelligence_scenario" ||
		definition.ScenarioSchema != 1 || execution.DecodeStrict(in.Facts, &facts) != nil {
		return nil, execution.ErrUnsupported
	}
	scenario := facts["intelligence_scenario"]
	if i.Schema == nil || !objectJSON(scenario) || contracts.Validate(i.Schema, scenario) != nil {
		return nil, execution.ErrUnsupported
	}
	req := &pb.OpenSimulationRequest{Context: in.Scope.Proto(), RequestId: in.Scope.SessionID, ScenarioJson: scenario, Seed: in.Seed, Mode: definition.Mode}
	res, err := providerRPC(ctx, i.Timeout, i.Token, func(call context.Context) (*pb.OpenSimulationResponse, error) {
		return i.RPC.OpenSimulation(call, req)
	})
	if err != nil || !execution.IDValid(res.GetSimulationId()) || res.GetCapabilityVersion() != definition.Capability ||
		res.GetSeedSupport() != "scripted_exact_model_best_effort" {
		return nil, execution.ErrDependency
	}
	return &simulation{Intelligence: i, scope: in.Scope, id: res.GetSimulationId()}, nil
}

func (s *simulation) Next(ctx context.Context, last []string) (execution.Action, error) {
	req := &pb.NextClientActionRequest{
		Context: s.scope.Proto(), RequestId: uuid.NewString(), SimulationId: s.id, Step: s.step, AgentMessages: last,
	}
	res, err := providerRPC(ctx, s.Timeout, s.Token, func(call context.Context) (*pb.NextClientActionResponse, error) {
		return s.RPC.NextClientAction(call, req)
	})
	if err != nil || res.GetSimulationId() != s.id || res.GetStep() != s.step {
		return execution.Action{}, execution.ErrDependency
	}
	action, err := simulationAction(res)
	if err == nil {
		s.step++
	}
	return action, err
}

func simulationAction(res *pb.NextClientActionResponse) (execution.Action, error) {
	action := execution.Action{
		Text: res.GetText(), Finished: res.GetAction() == "finish", Validity: "unknown", Reason: res.GetReason(),
	}
	switch res.GetAction() {
	case "finish":
		if action.Text != "" || res.GetIntent() != "" {
			return execution.Action{}, execution.ErrDependency
		}
	case "say":
		if strings.TrimSpace(action.Text) == "" || !utf8.ValidString(action.Text) ||
			strings.IndexByte(action.Text, 0) >= 0 || len(action.Text) > 24<<10 {
			return execution.Action{}, execution.ErrDependency
		}
	default:
		return execution.Action{}, execution.ErrDependency
	}
	if raw := res.GetMetadataJson(); len(raw) != 0 {
		var metadata map[string]json.RawMessage
		if execution.DecodeStrict(raw, &metadata) != nil {
			return execution.Action{}, execution.ErrDependency
		}
		if value, ok := metadata["validity"]; ok && json.Unmarshal(value, &action.Validity) != nil {
			return execution.Action{}, execution.ErrDependency
		}
		if value, ok := metadata["reason"]; ok {
			var reason string
			if json.Unmarshal(value, &reason) != nil {
				return execution.Action{}, execution.ErrDependency
			}
			if reason != "" {
				action.Reason = reason
			}
		}
	}
	switch action.Validity {
	case "unknown", "valid", "invalid":
	default:
		return execution.Action{}, execution.ErrDependency
	}
	if len(action.Reason) > 4096 || !utf8.ValidString(action.Reason) || strings.IndexByte(action.Reason, 0) >= 0 {
		return execution.Action{}, execution.ErrDependency
	}
	return action, nil
}

func (s *simulation) Close(ctx context.Context) error {
	req := &pb.CloseSimulationRequest{Context: s.scope.Proto(), RequestId: s.id, SimulationId: s.id}
	res, err := providerRPC(ctx, min(s.Timeout, time.Second), s.Token, func(call context.Context) (*pb.CloseSimulationResponse, error) {
		return s.RPC.CloseSimulation(call, req)
	})
	if err != nil || !res.GetClosed() {
		return execution.ErrDependency
	}
	return nil
}
