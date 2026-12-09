package practice

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"LearnGo/api/demo"

	"go.etcd.io/etcd/client/v3"
	"google.golang.org/grpc"
)

func TestEtcdGRPCRoundRobinAndFailover(t *testing.T) {
	endpoint := os.Getenv("ETCD_ENDPOINT")
	if endpoint == "" {
		t.Skip("set ETCD_ENDPOINT=127.0.0.1:2379 to run etcd integration tests")
	}

	cli, err := clientv3.New(clientv3.Config{
		Endpoints:   []string{endpoint},
		DialTimeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cli.Close()
	})

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	service := "etcd-round-robin-test"
	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cleanupCancel()
		_, _ = cli.Delete(cleanupCtx, ServicePrefix(service), clientv3.WithPrefix())
	}()

	replicaA, err := StartRegisteredGreeter(ctx, cli, service, "instance-a", "replica-A", 5)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := replicaA.Stop(); err != nil {
			t.Errorf("stop replica A: %v", err)
		}
	})

	replicaB, err := StartRegisteredGreeter(ctx, cli, service, "instance-b", "replica-B", 5)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := replicaB.Stop(); err != nil {
			t.Errorf("stop replica B: %v", err)
		}
	})

	conn, err := NewEtcdServiceConn(ctx, cli, service)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	client := demo.NewGreeterClient(conn)
	seen := make(map[string]bool)
	deadline := time.Now().Add(8 * time.Second)
	for len(seen) < 2 && time.Now().Before(deadline) {
		reply, err := callGreeter(ctx, client)
		if err != nil {
			continue
		}
		for _, label := range []string{"replica-A", "replica-B"} {
			if strings.Contains(reply.GetMessage(), label) {
				seen[label] = true
			}
		}
	}
	if !seen["replica-A"] || !seen["replica-B"] {
		t.Fatalf("round_robin did not reach both replicas: %v", seen)
	}

	if err := replicaA.Stop(); err != nil {
		t.Fatal(err)
	}

	successes := 0
	deadline = time.Now().Add(8 * time.Second)
	for successes < 5 && time.Now().Before(deadline) {
		reply, err := callGreeter(ctx, client)
		if err != nil {
			time.Sleep(50 * time.Millisecond)
			continue
		}
		if strings.Contains(reply.GetMessage(), "replica-A") {
			t.Fatalf("stopped replica A still received request: %q", reply.GetMessage())
		}
		if strings.Contains(reply.GetMessage(), "replica-B") {
			successes++
		}
	}
	if successes < 5 {
		t.Fatalf("remaining replica handled %d requests, want at least 5", successes)
	}
}

func callGreeter(ctx context.Context, client demo.GreeterClient) (*demo.HelloReply, error) {
	callCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	return client.SayHello(
		callCtx,
		&demo.HelloRequest{Name: "Codex"},
		grpc.WaitForReady(true),
	)
}
