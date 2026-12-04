package transport

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/poligon/runner/contracts"
	pb "github.com/poligon/runner/contracts/intelligencev1"
	"github.com/poligon/runner/internal/execution"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

func TestSimulationActionValidity(t *testing.T) {
	raw := &pb.NextClientActionResponse{Action: "finish", Reason: "max_turns",
		MetadataJson: []byte(`{"validity":"invalid","reason":"turn limit"}`)}
	got, err := simulationAction(raw)
	if err != nil || !got.Finished || got.Validity != "invalid" || got.Reason != "turn limit" {
		t.Fatalf("invalid finish lost its reason: %+v %v", got, err)
	}
	raw.MetadataJson = nil
	if got, err := simulationAction(raw); err != nil || got.Validity != "unknown" || got.Reason != "max_turns" {
		t.Fatalf("missing metadata: %+v %v", got, err)
	}
	raw.MetadataJson = []byte(`{"validity":"made-up"}`)
	if _, err := simulationAction(raw); !errors.Is(err, execution.ErrDependency) {
		t.Fatal("accepted invalid provider response")
	}
}

type droppedStepResponse struct {
	pb.IntelligenceServiceClient
	request  *pb.NextClientActionRequest
	response *pb.NextClientActionResponse
	calls    int
}

func (d *droppedStepResponse) NextClientAction(ctx context.Context, req *pb.NextClientActionRequest, opts ...grpc.CallOption) (*pb.NextClientActionResponse, error) {
	if req.Step != 0 {
		return d.IntelligenceServiceClient.NextClientAction(ctx, req, opts...)
	}
	d.calls++
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 30*time.Second {
		return nil, errors.New("provider deadline missing or too long")
	}
	response, err := d.IntelligenceServiceClient.NextClientAction(ctx, req, opts...)
	if err != nil {
		return nil, err
	}
	if d.calls == 1 {
		d.request, d.response = proto.CloneOf(req), response
		return nil, status.Error(codes.Unavailable, "lost response after provider committed step")
	}
	if !proto.Equal(req, d.request) || !proto.Equal(response, d.response) {
		return nil, errors.New("retry changed the request or provider response")
	}
	return response, nil
}

func TestRealIntelligenceSimulation(t *testing.T) {
	addr, root := os.Getenv("RUNNER_INTELLIGENCE_GRPC_ADDR"), os.Getenv("POLIGON_INTELLIGENCE_TEST_DIR")
	if addr == "" || root == "" {
		t.Skip("set RUNNER_INTELLIGENCE_GRPC_ADDR and POLIGON_INTELLIGENCE_TEST_DIR for the pinned Python server")
	}
	conn, err := LocalProviderConn(addr, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	schemas, err := contracts.Load()
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile(filepath.Join(root, "contracts", "fixtures", "integration", "open-request.json"))
	if err != nil {
		t.Fatal(err)
	}
	var published pb.OpenSimulationRequest
	if err := protojson.Unmarshal(fixture, &published); err != nil {
		t.Fatal(err)
	}
	rpc := &droppedStepResponse{IntelligenceServiceClient: pb.NewIntelligenceServiceClient(conn)}
	intel := Intelligence{RPC: rpc, Token: os.Getenv("RUNNER_INTELLIGENCE_TOKEN"), Timeout: 3 * time.Second, Schema: schemas.IntelligenceScenario}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	if !intel.Ready(ctx) {
		t.Fatal("authenticated Python simulation probe failed")
	}
	bad := intel
	bad.Token += "-invalid"
	if bad.Ready(ctx) {
		t.Fatal("Python probe accepted a bad service token")
	}
	facts, err := json.Marshal(map[string]json.RawMessage{"intelligence_scenario": published.ScenarioJson})
	if err != nil {
		t.Fatal(err)
	}
	input := execution.SimulationInput{
		Scope: execution.Scope{ProjectID: uuid.NewString(), RunID: uuid.NewString(), SessionID: uuid.NewString(), Attempt: 1},
		Seed:  published.Seed, Modality: "text", Facts: facts,
		Definition: json.RawMessage(`{"schema_version":1,"capability_version":"text.v1","mode":"scripted","scenario_source":"client_known_facts.intelligence_scenario","scenario_schema_version":1}`),
	}
	sim, err := intel.Open(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := intel.Open(ctx, input)
	if err != nil || replayed.(*simulation).id != sim.(*simulation).id {
		t.Fatalf("Open replay changed simulation: %v", err)
	}
	first, err := sim.Next(ctx, nil)
	if err != nil || first.Text == "" || first.Validity != "valid" || rpc.calls != 2 {
		t.Fatalf("step 0 retry failed: %+v, calls=%d, %v", first, rpc.calls, err)
	}
	next, err := sim.Next(ctx, []string{"Проверено"})
	if err != nil || next.Text == "" || next.Validity != "valid" {
		t.Fatalf("step 1 failed: %+v %v", next, err)
	}
	finish, err := sim.Next(ctx, []string{"Готово"})
	if err != nil || !finish.Finished || finish.Validity != "valid" {
		t.Fatalf("step 2 did not finish: %+v %v", finish, err)
	}
	for range 2 {
		if err := sim.Close(ctx); err != nil {
			t.Fatal("idempotent Close failed", err)
		}
	}
}
