package transport

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"time"

	"github.com/poligon/runner/internal/execution"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func LocalProviderConn(target string, limit int) (*grpc.ClientConn, error) {
	host, port, err := net.SplitHostPort(target)
	number, portErr := strconv.ParseUint(port, 10, 16)
	if err != nil || portErr != nil || number == 0 || !Loopback(host) {
		return nil, errors.New("provider address must be a loopback IP and port")
	}
	return grpc.NewClient(target, grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(limit), grpc.MaxCallSendMsgSize(limit)), grpc.WithDisableRetry())
}

func Loopback(host string) bool {
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.IsLoopback()
}

func providerAuth(ctx context.Context, token string) context.Context {
	return metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
}

// Each retry uses the same operation and is still bounded by the parent deadline.
func providerRPC[T any](ctx context.Context, timeout time.Duration, token string, call func(context.Context) (T, error)) (response T, err error) {
	ctx = providerAuth(ctx, token)
	for range 2 {
		if err = execution.CheckLease(ctx); err != nil {
			return response, err
		}
		attempt, cancel := context.WithTimeout(ctx, min(timeout, 30*time.Second))
		response, err = call(attempt)
		cancel()
		if code := status.Code(err); code != codes.Unavailable && code != codes.DeadlineExceeded {
			break
		}
	}
	return response, err
}
