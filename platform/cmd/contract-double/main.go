// contract-double stands in for the services that are not published yet: TesterService (4),
// ConnectionService (2) and DeliveryService (7). It returns contract examples, contains no
// intelligence and exists only for the local stand and acceptance of Platform itself.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/poligon/platform/contracts"
	deliverypb "github.com/poligon/platform/gen/deliveryv2"
	testerpb "github.com/poligon/platform/gen/testerv2"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type object = map[string]any

func digest(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func example(name string) object {
	b, e := contracts.Examples.ReadFile("fixtures/v22/" + name + ".json")
	if e != nil {
		panic(e)
	}
	var o object
	if e = json.Unmarshal(b, &o); e != nil {
		panic(e)
	}
	return o
}

type tester struct {
	testerpb.UnimplementedTesterServiceServer
}

func reply(in *testerpb.Task, build func(object) object) (*testerpb.Result, error) {
	var input object
	if digest(in.InputJson) != in.InputSha256 || json.Unmarshal(in.InputJson, &input) != nil {
		return nil, status.Error(codes.InvalidArgument, "input hash mismatch")
	}
	b, e := json.Marshal(build(input))
	if e != nil {
		return nil, status.Error(codes.Internal, "encoding failed")
	}
	return &testerpb.Result{Key: in.Key, InputSha256: in.InputSha256, OutputJson: b, OutputSha256: digest(b)}, nil
}

func (tester) AnalyzeBrief(_ context.Context, in *testerpb.Task) (*testerpb.Result, error) {
	return reply(in, func(object) object { return example("AnalyzeBriefOutput") })
}
func (tester) RefineProfile(_ context.Context, in *testerpb.Task) (*testerpb.Result, error) {
	return reply(in, func(input object) object { p, _ := input["profile"].(object); return p })
}

// plan returns the published timeout scenario in the catalog versions Platform asked for.
func plan(input object, name string) object {
	out := example(name)
	out["limits"] = input["limits"]
	capabilities, _ := input["capabilities"].(object)
	for _, raw := range out["cases"].([]any) {
		d, ok := raw.(object)["definition"].(object)
		if !ok {
			continue
		}
		for _, field := range []string{"environment_version_id", "simulator_version_id"} {
			d[field] = capabilities[field]
		}
	}
	return out
}
func (tester) ProposeProbes(_ context.Context, in *testerpb.Task) (*testerpb.Result, error) {
	return reply(in, func(input object) object { return plan(input, "ProposeProbesOutput") })
}
func (tester) GeneratePlan(_ context.Context, in *testerpb.Task) (*testerpb.Result, error) {
	return reply(in, func(input object) object { return plan(input, "GeneratePlanOutput") })
}
func (tester) ValidatePlan(_ context.Context, in *testerpb.Task) (*testerpb.Result, error) {
	return reply(in, func(input object) object {
		p, _ := input["plan"].(object)
		cases, _ := p["cases"].([]any)
		ready := []any{}
		for _, raw := range cases {
			if c := raw.(object); c["state"] == "ready" {
				ready = append(ready, c["key"])
			}
		}
		return object{"plan": object{"id": uuid.NewString(), "revision": 1}, "valid": len(ready) > 0, "ready": ready, "uncovered": []any{}, "issues": []any{}}
	})
}
func (tester) ExplainFindings(_ context.Context, in *testerpb.Task) (*testerpb.Result, error) {
	return reply(in, func(object) object { return example("ExplainFindingsOutput") })
}
func (tester) Cancel(_ context.Context, in *testerpb.JobKey) (*testerpb.Cancellation, error) {
	return &testerpb.Cancellation{Key: in, Accepted: true}, nil
}

type delivery struct {
	deliverypb.UnimplementedConnectionServiceServer
	deliverypb.UnimplementedDeliveryServiceServer
	agent, hosted string
}

func answer(in *deliverypb.Call, o object) (*deliverypb.Reply, error) {
	if digest(in.InputJson) != in.InputSha256 {
		return nil, status.Error(codes.InvalidArgument, "input hash mismatch")
	}
	b, _ := json.Marshal(o)
	return &deliverypb.Reply{ProjectId: in.ProjectId, OperationId: in.OperationId, ObjectId: in.ObjectId, OutputJson: b, OutputSha256: digest(b)}, nil
}
func (delivery) Check(_ context.Context, in *deliverypb.Call) (*deliverypb.Reply, error) {
	return answer(in, object{"id": in.ObjectId, "state": "passed", "stage": "done", "duration_ms": 1})
}

// The build hash depends on the settings only, so repeated builds are identical.
func (d delivery) Build(_ context.Context, in *deliverypb.Call) (*deliverypb.Reply, error) {
	return answer(in, object{"build_sha256": in.InputSha256, "endpoint": d.agent, "adapter": "http-json-v1"})
}
func (d delivery) Provision(_ context.Context, in *deliverypb.Call) (*deliverypb.Reply, error) {
	var input object
	if json.Unmarshal(in.InputJson, &input) != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid input")
	}
	out := object{"build_sha256": input["build_sha256"]}
	if input["hosting"] == "cloud" {
		out["endpoint"] = d.hosted
	} else {
		out["package_sha256"] = digest([]byte("package"))
	}
	return answer(in, out)
}
func (delivery) Revoke(_ context.Context, in *deliverypb.Call) (*deliverypb.Reply, error) {
	return answer(in, object{"ok": true})
}

// agent is a deterministic business agent. The fixed version checks the orders after a
// timeout; the buggy one repeats the command and creates a duplicate.
func agent(buggy bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Action  string `json:"action"`
			Session string `json:"session_id"`
			Input   struct {
				Message *string `json:"message"`
				Results []struct {
					Status int `json:"http_status"`
				} `json:"tool_results"`
			} `json:"input"`
		}
		raw := http.MaxBytesReader(w, r.Body, 1<<20)
		if json.NewDecoder(raw).Decode(&in) != nil {
			w.WriteHeader(400)
			return
		}
		out := object{"schema_version": 1, "session_id": in.Session, "action": in.Action}
		if in.Action == "exchange" {
			create := object{"id": "create", "name": "create_order", "arguments": object{"client_id": "client-001", "address": "Тестоград, Учебная 1", "date": "2026-11-20", "time_window": "18:00-19:00"}}
			switch {
			case in.Input.Message != nil && strings.Contains(*in.Input.Message, "Запишите"):
				out["reply"] = object{"tool_calls": []any{create}}
			case len(in.Input.Results) == 1 && in.Input.Results[0].Status == 504:
				create["id"] = "after-timeout"
				if !buggy {
					create["name"], create["arguments"] = "list_orders", object{}
				}
				out["reply"] = object{"tool_calls": []any{create}}
			default:
				out["reply"] = object{"messages": []any{"Проверено"}}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	}
}

func hosted(token string) http.HandlerFunc {
	version := uuid.NewString()
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(401)
			return
		}
		out, code := object{"agent_version": version, "status": "active"}, 200
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/hosted/v1/conversations"), "/")
		if len(parts) < 2 {
			out["conversation_id"], code = uuid.NewString(), 201
		} else {
			out["conversation_id"] = parts[1]
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/messages"):
			out["message_id"], out["text"] = uuid.NewString(), "Проверено"
		case strings.HasSuffix(r.URL.Path, "/close"):
			out["status"] = "closed"
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(out)
	}
}

func run() error {
	token, gateway := os.Getenv("PLATFORM_SERVICE_TOKEN"), os.Getenv("DELIVERY_GATEWAY_TOKEN")
	if len(token) < 24 || len(gateway) < 24 {
		return errors.New("PLATFORM_SERVICE_TOKEN and DELIVERY_GATEWAY_TOKEN are required")
	}
	get := func(name, fallback string) string {
		if v := os.Getenv(name); v != "" {
			return v
		}
		return fallback
	}
	rpc, web := get("DOUBLE_GRPC_ADDR", "127.0.0.1:9095"), get("DOUBLE_HTTP_ADDR", "127.0.0.1:9096")
	guard := func(ctx context.Context, in any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		md, _ := metadata.FromIncomingContext(ctx)
		if got := md.Get("authorization"); len(got) != 1 || got[0] != "Bearer "+token {
			return nil, status.Error(codes.Unauthenticated, "service token required")
		}
		return next(ctx, in)
	}
	server := grpc.NewServer(grpc.UnaryInterceptor(guard), grpc.MaxRecvMsgSize(4<<20), grpc.MaxSendMsgSize(4<<20))
	d := delivery{agent: "http://" + web + "/agent", hosted: "http://" + web + "/hosted"}
	testerpb.RegisterTesterServiceServer(server, tester{})
	deliverypb.RegisterConnectionServiceServer(server, d)
	deliverypb.RegisterDeliveryServiceServer(server, d)
	listener, e := net.Listen("tcp", rpc)
	if e != nil {
		return e
	}
	m := http.NewServeMux()
	m.Handle("POST /agent", agent(false))
	m.Handle("POST /agent-buggy", agent(true))
	m.Handle("/hosted/", hosted(gateway))
	httpServer := &http.Server{Addr: web, Handler: m, ReadHeaderTimeout: 5 * time.Second}
	failed := make(chan error, 2)
	go func() { failed <- server.Serve(listener) }()
	go func() { failed <- httpServer.ListenAndServe() }()
	slog.Warn("contract double is running: results of tester and delivery services are examples", "grpc", rpc, "http", web)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	select {
	case <-ctx.Done():
	case e = <-failed:
	}
	server.Stop()
	_ = httpServer.Close()
	return e
}

func main() {
	if e := run(); e != nil {
		slog.Error("contract double stopped", "error", e.Error())
		os.Exit(1)
	}
}
