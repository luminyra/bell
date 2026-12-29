package rpc

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/luminyra/trans/rpc/mw"
	"google.golang.org/grpc"
)

func TestAdminCapacity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		deadline, load := adminCapacity()
		route := mw.UnaryService(adminPrefix, []mw.Server{deadline, load}, nil, errNotOperator)
		info := &grpc.UnaryServerInfo{FullMethod: adminPrefix + "GetOperator"}
		hold := make(chan struct{})
		defer close(hold)
		for range adminCalls {
			go func() {
				_, err := route.Unary(t.Context(), nil, info, func(ctx context.Context, _ any) (any, error) {
					until, ok := ctx.Deadline()
					if !ok || time.Until(until) != adminTimeout {
						t.Errorf("deadline = %v, want %v from now", until, adminTimeout)
					}
					<-hold
					return nil, nil
				})
				if err != nil {
					t.Errorf("admission: %v", err)
				}
			}()
		}
		synctest.Wait()
		caller, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		start := time.Now()
		_, err := route.Unary(caller, nil, info, func(context.Context, any) (any, error) {
			t.Fatal("exceeded admin capacity")
			return nil, nil
		})
		if err != errBusy || time.Since(start) != time.Second {
			t.Fatalf("queued call returned %v after %v", err, time.Since(start))
		}
		go func() {
			time.Sleep(time.Second)
			hold <- struct{}{}
		}()
		_, err = route.Unary(t.Context(), nil, info, func(ctx context.Context, _ any) (any, error) {
			until, ok := ctx.Deadline()
			if !ok || time.Until(until) != adminTimeout-time.Second {
				t.Errorf("queue time was not charged to deadline: %v", until)
			}
			return nil, errViewerOnly
		})
		if err != errViewerOnly {
			t.Fatalf("changed handler error: %v", err)
		}
	})
}
