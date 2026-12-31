package platform

import (
	"context"
	"log/slog"
	"os"
	"sync"
	"time"

	deliverypb "github.com/poligon/platform/gen/deliveryv2"
	testerpb "github.com/poligon/platform/gen/testerv2"
	"google.golang.org/grpc"
)

// NewRemoteServices connects the optional 2.2 services. A service without an address
// stays nil, and its commands answer 503 instead of queueing work nobody can do.
func NewRemoteServices(c Config) (*RemoteServices, func(), error) {
	remote, open := &RemoteServices{}, []*grpc.ClientConn{}
	stop := func() {
		for _, conn := range open {
			_ = conn.Close()
		}
	}
	for _, service := range []struct {
		address, token string
		target         *string
		use            func(*grpc.ClientConn)
	}{
		{c.TesterAddr, "TESTER_SERVICE_TOKEN", &remote.TesterToken, func(conn *grpc.ClientConn) { remote.Tester = testerpb.NewTesterServiceClient(conn) }},
		{c.ConnectionAddr, "CONNECTION_SERVICE_TOKEN", &remote.ConnectionToken, func(conn *grpc.ClientConn) { remote.Connection = deliverypb.NewConnectionServiceClient(conn) }},
		{c.DeliveryAddr, "DELIVERY_SERVICE_TOKEN", &remote.DeliveryAuth, func(conn *grpc.ClientConn) { remote.Delivery = deliverypb.NewDeliveryServiceClient(conn) }},
	} {
		if service.address == "" {
			continue
		}
		conn, e := ValidatorConnection(c, service.address)
		if e != nil {
			stop()
			return nil, nil, e
		}
		open = append(open, conn)
		*service.target = env(service.token, os.Getenv("PLATFORM_SERVICE_TOKEN"))
		service.use(conn)
	}
	return remote, stop, nil
}

// RunBackground executes stored tasks and account messages until ctx ends.
func (a *App) RunBackground(ctx context.Context, workers int) {
	var group sync.WaitGroup
	loop := func(name string, idle time.Duration, step func(context.Context) (bool, error)) {
		group.Go(func() {
			for ctx.Err() == nil {
				busy, e := step(ctx)
				if e != nil && ctx.Err() == nil {
					slog.Error("background step failed", "step", name, "error", e.Error())
				}
				if busy && e == nil {
					continue
				}
				select {
				case <-ctx.Done():
				case <-time.After(idle):
				}
			}
		})
	}
	for range workers {
		loop("task", time.Second, a.RunTask)
	}
	loop("message", 5*time.Second, a.DeliverMessages)
	loop("cancel", 2*time.Second, func(ctx context.Context) (bool, error) { return false, a.CancelRemoteTasks(ctx) })
	loop("settlement", 10*time.Second, func(ctx context.Context) (bool, error) { return false, a.SettlePlanRuns(ctx) })
	loop("cleanup", 10*time.Minute, func(ctx context.Context) (bool, error) { return false, a.CleanExpired(ctx) })
	group.Wait()
}

// CleanExpired removes short-lived rows that no longer have any effect.
func (a *App) CleanExpired(ctx context.Context) error {
	for _, sql := range []string{
		"DELETE FROM api_idempotency WHERE expires_at<now()-interval '1 day'",
		"DELETE FROM login_challenges WHERE expires_at<now()",
		"DELETE FROM totp_setups WHERE expires_at<now()",
		"DELETE FROM sms_daily_usage WHERE day<current_date-31",
	} {
		if _, e := a.DB.Pool.Exec(ctx, sql); e != nil {
			return e
		}
	}
	return nil
}
