package platform

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/structpb"
	"net"
	"testing"
)

type structTestService interface{}

func validatorDouble(t *testing.T, response Object, rpcError error) *grpc.ClientConn {
	t.Helper()
	l := bufconn.Listen(1 << 20)
	s := grpc.NewServer()
	s.RegisterService(&grpc.ServiceDesc{ServiceName: "poligon.intelligence.v1.IntelligenceService", HandlerType: (*structTestService)(nil), Methods: []grpc.MethodDesc{{MethodName: "GetCapabilities", Handler: func(_ any, ctx context.Context, decode func(any) error, _ grpc.UnaryServerInterceptor) (any, error) {
		request := &structpb.Struct{}
		if e := decode(request); e != nil {
			return nil, e
		}
		if rpcError != nil {
			return nil, rpcError
		}
		return structpb.NewStruct(protoObject(response))
	}}}}, struct{}{})
	go s.Serve(l)
	t.Cleanup(s.Stop)
	conn, e := grpc.NewClient("passthrough:///validator", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return l.Dial() }))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}
func assertAPIError(t *testing.T, e error, want int, code string) {
	t.Helper()
	var api *APIError
	if !errors.As(e, &api) || api.Status != want || api.Code != code {
		t.Fatalf("want %d %s, got %v", want, code, e)
	}
}
func TestValidatorRejectsEmptyResponseAndMapsErrors(t *testing.T) {
	for _, tc := range []struct {
		name     string
		response Object
		rpc      error
		status   int
		code     string
	}{{"empty response", Object{}, nil, 503, "INVALID_PROVIDER_RESPONSE"}, {"wrong errors shape", Object{"errors": "ignored"}, nil, 503, "INVALID_PROVIDER_RESPONSE"}, {"validation error", Object{"errors": []any{Object{"path": "/template_id", "code": "UNSUPPORTED", "message": "Unknown template"}}}, nil, 422, "VALIDATION_ERROR"}, {"unavailable", nil, status.Error(codes.Unavailable, "offline"), 503, "DEPENDENCY_UNAVAILABLE"}, {"wrong role", nil, status.Error(codes.PermissionDenied, "role"), 503, "DEPENDENCY_AUTH_FAILED"}, {"invalid input", nil, status.Error(codes.InvalidArgument, "bad"), 422, "VALIDATION_ERROR"}} {
		t.Run(tc.name, func(t *testing.T) {
			conn := validatorDouble(t, tc.response, tc.rpc)
			_, e := (&RemoteValidators{}).call(context.Background(), conn, "/poligon.intelligence.v1.IntelligenceService/GetCapabilities", Object{})
			assertAPIError(t, e, tc.status, tc.code)
		})
	}
}
func TestProviderDefinitionAndSchemaMustMatchCatalog(t *testing.T) {
	catalog, e := IntegrationCatalog()
	if e != nil {
		t.Fatal(e)
	}
	version := catalog["versions"].([]any)[1].(map[string]any)
	response := Object{"errors": []any{}, "supported": true, "schema_hashes": sub(sub(catalog, "provider_schema_hashes"), "intelligence"), "definition": version["definition"], "definition_sha256": version["definition_sha256"], "capability_version": str(sub(version, "definition"), "capability_version")}
	for _, kind := range []string{"match", "different definition", "different schema", "missing supported"} {
		t.Run(kind, func(t *testing.T) {
			out := obj(encode(response))
			switch kind {
			case "different definition":
				sub(out, "definition")["mode"] = "model"
			case "different schema":
				sub(out, "schema_hashes")["Scenario"] = "wrong"
			case "missing supported":
				delete(out, "supported")
			}
			v := &RemoteValidators{Intelligence: validatorDouble(t, out, nil)}
			e := v.checkCapability(context.Background(), "intelligence", Object{"modality": "text"}, version)
			if kind == "match" {
				if e != nil {
					t.Fatal(e)
				}
			} else if kind == "missing supported" {
				assertAPIError(t, e, 503, "INVALID_PROVIDER_RESPONSE")
			} else {
				assertAPIError(t, e, 503, "PROVIDER_VERSION_MISMATCH")
			}
		})
	}
}
func TestIntegrationCatalogIsIdempotentAndImmutable(t *testing.T) {
	a := &App{DB: integrationDB(t)}
	ctx := context.Background()
	if e := a.SeedCatalog(ctx); e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 2; i++ {
		if e := a.SeedIntegrationCatalog(ctx); e != nil {
			t.Fatal(e)
		}
	}
	var count int
	if e := a.DB.Pool.QueryRow(ctx, "SELECT count(*) FROM versions").Scan(&count); e != nil || count != 5 {
		t.Fatalf("catalog count: %d %v", count, e)
	}
	catalog, _ := IntegrationCatalog()
	version := obj(encode(catalog["versions"].([]any)[1]))
	sub(version, "definition")["mode"] = "model"
	_, h, _ := canonical(version["definition"])
	version["definition_sha256"] = h
	assertAPIError(t, a.seedVersions(ctx, []Object{version}), 409, "VERSION_CONFLICT")
	if e := a.DB.Tx(ctx, func(tx pgx.Tx) error {
		var sha string
		return tx.QueryRow(ctx, "SELECT definition_sha256 FROM versions WHERE id=$1", version["id"]).Scan(&sha)
	}); e != nil {
		t.Fatal(e)
	}
}
