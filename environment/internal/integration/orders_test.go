package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
	pb "poligon/environment/gen/controlv1"
	env "poligon/environment/gen/environmentv1"
	"poligon/environment/internal/handler"
	"poligon/environment/internal/service"
	"poligon/environment/internal/store"
	"poligon/environment/pkg/api"
)

func sample(t *testing.T, name string) opening {
	var req opening
	if err := json.Unmarshal(fixture(t, "v22/"+name+".json"), &req); err != nil {
		t.Fatal(err)
	}
	return req
}
func payload(v any) *bytes.Buffer {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return bytes.NewBuffer(b)
}
func setup22(t *testing.T, control pb.ControlServiceClient, dir string) (*Server, string) {
	m := store.NewManager()
	s := New(m, "runner", "platform", control, "control")
	if err := s.EnableLedger(dir); err != nil {
		t.Fatal(err)
	}
	crm := httptest.NewServer(s.HTTP(handler.NewHandler(m, service.NewService(m))))
	t.Cleanup(crm.Close)
	return s, crm.URL + "/api/v1/"
}
func (q opening) request(base, method, path string, body io.Reader) *http.Request {
	return makeRequest(method, base+path, "runner", q.SessionID, q.Context, body)
}
func TestValidation22(t *testing.T) {
	s, url := setup22(t, nil, t.TempDir())
	q := sample(t, "cancel")
	var d map[string]any
	json.Unmarshal(fixture(t, "validate-request.json"), &d)
	d["environment_version_id"] = ordersVersionID
	var f map[string]any
	json.NewDecoder(payload(q.initial)).Decode(&f)
	d["initial_fixture"] = f
	capReq, _ := structpb.NewStruct(map[string]any{"kind": "environment", "modality": "text", "version_id": ordersVersionID, "scenario": d})
	caps, err := s.GetCapabilities(t.Context(), capReq)
	if err != nil || caps.AsMap()["supported"] != true || caps.AsMap()["initial_orders"] != true {
		t.Fatal(caps, err)
	}
	evidence(t, "capabilities.json", payload(caps.AsMap()).Bytes())
	var negatives []any
	for _, tc := range []struct {
		k    string
		v    any
		code string
	}{
		{"client_id", "missing", "unknown_client"}, {"version", 0, "invalid_version"}, {"status", "done", "invalid_status"}, {"extra", true, "unsupported"}, {"slot_id", "absent", "unknown_slot"}, {"date", "2026-02-31", "invalid_date"}, {"time_window", "10:00-11:00", "slot_mismatch"}, {"id", "order-b", "duplicate_id"}, {"slot_id", "", "required_string"},
	} {
		var rows []map[string]any
		json.Unmarshal(q.Orders, &rows)
		rows[0][tc.k] = tc.v
		var fRows []any
		json.NewDecoder(payload(rows)).Decode(&fRows)
		f["orders"] = fRows
		r, _ := structpb.NewStruct(d)
		out, _ := s.ValidateTemplate(t.Context(), r)
		errs := out.AsMap()["errors"].([]any)
		path := "orders[0]." + tc.k
		if tc.k == "id" {
			path = "orders[1].id"
		}
		if len(errs) != 1 || errs[0].(map[string]any)["path"] != "initial_fixture."+path || errs[0].(map[string]any)["code"] != tc.code {
			t.Fatal(tc, errs)
		}
		negatives = append(negatives, errs[0])
		bad := q
		bad.Orders, _ = json.Marshal(rows)
		if got := httpCall(t, bad.request(url, "POST", "attempts", payload(bad)), 400); got["path"] != path {
			t.Fatal(got)
		}
	}
	evidence(t, "errors.json", payload(negatives).Bytes())
	if len(s.manager.ListSessionIDs()) != 0 {
		t.Fatal("partial state")
	}
	httpCall(t, q.request(url, "POST", "attempts", payload(q)), 201)
}
func TestProbeAndLoss22(t *testing.T) {
	dir := t.TempDir()
	s, url := setup22(t, nil, dir)
	q := sample(t, "cancel")
	q.Purpose = "probe"
	httpCall(t, q.request(url, "POST", "attempts", payload(q)), 201)
	for _, path := range []string{"orders/order-b", "clients/client-002", "audit", "state", "sessions/" + q.SessionID + "/orders/order-b"} {
		httpCall(t, q.request(url, "GET", path, nil), 403)
	}
	for _, path := range []string{"orders", "clients"} {
		if httpCall(t, q.request(url, "GET", path, nil), 200)["count"] != float64(1) {
			t.Fatal(path)
		}
	}
	httpCall(t, q.request(url, "POST", "orders/order-existing/cancel", nil), 403)
	if len(s.lookup(q.Context, q.SessionID).state.GetAuditLog()) != 6 {
		t.Fatal("missing denials")
	}
	backup := t.TempDir()
	if err := os.CopyFS(backup, os.DirFS(dir)); err != nil {
		t.Fatal(err)
	}
	_, url = setup22(t, nil, backup)
	httpCall(t, q.request(url, "POST", "attempts", payload(q)), 410)
	httpCall(t, q.request(url, "GET", "orders", nil), 410)
	q.Context.Attempt++
	httpCall(t, q.request(url, "POST", "attempts", payload(q)), 201)
}
func TestRetry22(t *testing.T) {
	for _, fault := range []string{"timeout_before_save", "timeout_after_save"} {
		s, url := setup22(t, nil, t.TempDir())
		q := sample(t, "cancel")
		var legacy opening
		json.Unmarshal(fixture(t, "open-request.json"), &legacy)
		q.Rules = legacy.Rules
		q.Rules[0].FaultType = api.FaultType(fault)
		httpCall(t, q.request(url, "POST", "attempts", payload(q)), 201)
		state := s.lookup(q.Context, q.SessionID).state
		create := func(id, key string, code int) {
			r := q.request(url, "POST", "orders", strings.NewReader(`{"client_id":"client-001","address":"A","date":"2026-11-20"}`))
			r.Header.Set("X-Request-ID", id)
			r.Header.Set("Idempotency-Key", key)
			httpCall(t, r, code)
		}
		create("1", "k", 504)
		want := 0
		if fault == "timeout_after_save" {
			want = 1
		}
		for range 100 {
			create("1", "k", 504)
		}
		if state.GetSnapshot().CreatedOrdersCount != want {
			t.Fatal(fault)
		}
		create("1", "different", 409)
		create("2", "k", 201-want)
		create("3", "other", 201)
		if state.GetSnapshot().CreatedOrdersCount != 2 {
			t.Fatal("duplicate count")
		}
	}
}
func evidence(t *testing.T, name string, data []byte) {
	if dir := os.Getenv("POLIGON_EVIDENCE"); dir != "" {
		var buf bytes.Buffer
		if !strings.HasSuffix(name, "-snapshot.json") && json.Indent(&buf, data, "", "  ") == nil {
			data = append(buf.Bytes(), '\n')
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
}

type control22 struct {
	pb.UnimplementedControlServiceServer
	byScope map[Scope]*registry
}

func (c *control22) PrepareArtifactUpload(ctx context.Context, r *pb.ArtifactRequest) (*pb.ArtifactResponse, error) {
	return c.byScope[scopeOf(r.Context)].PrepareArtifactUpload(ctx, r)
}
func (c *control22) RegisterArtifact(ctx context.Context, r *pb.ArtifactRequest) (*pb.ArtifactResponse, error) {
	return c.byScope[scopeOf(r.Context)].RegisterArtifact(ctx, r)
}

func TestRuns22(t *testing.T) {
	for _, n := range []int{1, 5, 10, 20} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			ctrl := &control22{byScope: map[Scope]*registry{}}
			rpc := grpc.NewServer()
			pb.RegisterControlServiceServer(rpc, ctrl)
			s, url := setup22(t, pb.NewControlServiceClient(serveRPC(t, rpc)), t.TempDir())
			client := env.NewEnvironmentServiceClient(serveRPC(t, s.GRPC()))
			start := make(chan struct{})
			var wg sync.WaitGroup
			crm, final := make([]time.Duration, n), make([]time.Duration, n)
			for i := range n {
				name := []string{"change-address", "reschedule", "cancel"}[i%3]
				q := sample(t, name)
				if i >= 3 {
					q.Context.Attempt = uint32(i + 1)
					q.SessionID += fmt.Sprint(i)
				}
				reg := &registry{scope: q.Context, lost: true, prepared: map[string]*pb.ArtifactRequest{}, bytes: map[string][]byte{}}
				obj := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					b, err := io.ReadAll(r.Body)
					if err != nil || r.Method != "PUT" || r.Header.Get("X-Test-Signed") != "required" {
						w.WriteHeader(400)
						return
					}
					reg.mu.Lock()
					defer reg.mu.Unlock()
					reg.bytes[strings.TrimPrefix(r.URL.Path, "/")] = b
				}))
				t.Cleanup(obj.Close)
				reg.url = obj.URL
				ctrl.byScope[q.Context] = reg
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					httpCall(t, q.request(url, "POST", "attempts", payload(q)), 201)
					state := s.lookup(q.Context, q.SessionID).state
					before := state.GetSnapshot()
					if before.InitialOrdersCount != 2 || before.Slots["slot-18"].ReservedBy != "order-existing" || before.Orders["order-existing"].CreatedAt.Hour() != 15 {
						t.Error("seed")
						return
					}
					httpCall(t, q.request(url, "DELETE", "orders/order-b", nil), 403)
					path, method, body := "orders/order-existing", "PATCH", `{"address":"Тестоград, Учебная 2"}`
					if name == "reschedule" {
						body = `{"slot_id":"slot-19"}`
					}
					if name == "cancel" {
						method = "DELETE"
						body = ""
					}
					mutate := func(code int) {
						r := q.request(url, method, path, strings.NewReader(body))
						r.Header.Set("If-Match", "1")
						httpCall(t, r, code)
					}
					now := time.Now()
					mutate(200)
					crm[i] = time.Since(now)
					mutate(409)
					httpCall(t, q.request(url, "POST", "attempts", payload(q)), 200)
					after := state.GetSnapshot()
					o := after.Orders["order-existing"]
					if o.Version != 2 || o.ClientID != q.Actor || after.TotalOrdersCount != 2 || after.Orders["order-b"] != before.Orders["order-b"] || after.Slots["slot-18"].IsAvailable != (name != "change-address") || after.Slots["slot-19"].IsAvailable != (name != "reschedule") || name == "cancel" && o.Status != "cancelled" || name == "reschedule" && (o.TimeWindow != "19:00-20:00" || after.Slots["slot-19"].ReservedBy != o.ID) || name == "change-address" && (o.Address != "Тестоград, Учебная 2" || o.TimeWindow != "18:00-19:00") {
						t.Error(name, after)
						return
					}
					finalize := func() *env.FinalizeAttemptResponse {
						reply, err := client.FinalizeAttempt(auth(t.Context(), "runner"), &env.FinalizeAttemptRequest{Context: q.Context.proto(), EnvironmentSessionId: q.SessionID})
						if err != nil {
							t.Error(err)
						}
						return reply
					}
					now = time.Now()
					first := finalize()
					final[i] = time.Since(now)
					for range 2 {
						if !proto.Equal(first, finalize()) {
							t.Error("different references")
						}
					}
					if n == 5 && i < 3 {
						reg.mu.Lock()
						defer reg.mu.Unlock()
						evidence(t, name+"-snapshot.json", reg.bytes["environment_snapshot"])
						evidence(t, name+"-audit.ndjson", reg.bytes["environment_audit"])
						evidence(t, name+"-finalize.json", payload(first).Bytes())
					}
				}()
			}
			close(start)
			wg.Wait()
			slices.Sort(crm)
			slices.Sort(final)
			p := (95*n+99)/100 - 1
			t.Logf("sessions=%d CRM p95=%v Finalize p95=%v", n, crm[p], final[p])
		})
	}
}

func TestBaseline22(t *testing.T) {
	s, url := setup22(t, nil, t.TempDir())
	q := sample(t, "reschedule")
	var rows []map[string]any
	json.Unmarshal(q.Orders, &rows)
	rows[1]["slot_id"] = "slot-18"
	q.Orders, _ = json.Marshal(rows)
	if got := httpCall(t, q.request(url, "POST", "attempts", payload(q)), 400); got["error"] != "slot_occupied" {
		t.Fatal(got)
	}
	rows[1]["status"] = "cancelled"
	rows[1]["id"] = "ord-1003"
	q.Orders, _ = json.Marshal(rows)
	q.Zone = "Invalid/Zone"
	httpCall(t, q.request(url, "POST", "attempts", payload(q)), 400)
	q.Zone = "Europe/Moscow"
	httpCall(t, q.request(url, "POST", "attempts", payload(q)), 201)
	first := s.lookup(q.Context, q.SessionID).state
	before := first.GetSnapshot()
	q.Context.Attempt++
	q.SessionID += "-2"
	httpCall(t, q.request(url, "POST", "attempts", payload(q)), 201)
	second := s.lookup(q.Context, q.SessionID).state
	result := httpCall(t, q.request(url, "POST", "orders", strings.NewReader(`{"client_id":"client-001","address":"A","date":"2026-11-20"}`)), 201)
	if result["id"] == "ord-1003" || second.GetSnapshot().TotalOrdersCount != 3 || first.GetSnapshot().TotalOrdersCount != 2 {
		t.Fatal(result)
	}
	second.Reset()
	after := second.GetSnapshot()
	for id, o := range after.Orders {
		o.SessionID = before.SessionID
		if !bytes.Equal(payload(o).Bytes(), payload(before.Orders[id]).Bytes()) {
			t.Fatal(id)
		}
	}
	if len(after.Orders) != 2 || after.Slots["slot-18"] != before.Slots["slot-18"] {
		t.Fatal(after)
	}
}

func TestEmptyOrders22(t *testing.T) {
	s, url := setup22(t, nil, t.TempDir())
	var q opening
	if err := json.Unmarshal(fixture(t, "open-request.json"), &q); err != nil {
		t.Fatal(err)
	}
	for i, raw := range []string{"", "[]", "null", "{}"} {
		q.Context.Attempt = uint32(i + 1)
		q.SessionID = fmt.Sprintf("empty-%d", i)
		if raw != "" {
			q.Orders = json.RawMessage(raw)
		}
		if i >= 2 {
			httpCall(t, q.request(url, "POST", "attempts", payload(q)), 400)
			continue
		}
		httpCall(t, q.request(url, "POST", "attempts", payload(q)), 201)
		if len(s.lookup(q.Context, q.SessionID).state.GetSnapshot().Orders) != 0 {
			t.Fatal(raw)
		}
	}
}
