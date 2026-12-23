package practice

import (
	"errors"
	"fmt"
	"sync"
	"testing"
)

func TestLeastInFlightBalancerAcquireAndRelease(t *testing.T) {
	const (
		addrA = "127.0.0.1:9001"
		addrB = "127.0.0.1:9002"
		addrC = "127.0.0.1:9003"
	)
	lb, err := NewLeastInFlightBalancer([]string{addrA, addrB, addrC})
	if err != nil {
		t.Fatal(err)
	}

	leaseA := mustAcquireLease(t, lb, addrA)
	leaseB := mustAcquireLease(t, lb, addrB)
	leaseC := mustAcquireLease(t, lb, addrC)
	leaseA2 := mustAcquireLease(t, lb, addrA)

	if got, want := lb.InFlight(addrA), 2; got != want {
		t.Fatalf("InFlight(%q) = %d, want %d", addrA, got, want)
	}
	if got, want := lb.InFlight(addrB), 1; got != want {
		t.Fatalf("InFlight(%q) = %d, want %d", addrB, got, want)
	}
	if got, want := lb.InFlight(addrC), 1; got != want {
		t.Fatalf("InFlight(%q) = %d, want %d", addrC, got, want)
	}

	leaseA.Release()
	leaseA.Release()
	if got, want := lb.InFlight(addrA), 1; got != want {
		t.Fatalf("InFlight(%q) after duplicate Release = %d, want %d", addrA, got, want)
	}

	// 三者都为 1 时按快照顺序选择 A。
	leaseNext := mustAcquireLease(t, lb, addrA)

	leaseB.Release()
	leaseC.Release()
	leaseA2.Release()
	leaseNext.Release()
	if got := lb.InFlight(addrA); got != 0 {
		t.Fatalf("InFlight(%q) = %d, want 0", addrA, got)
	}
	if got := lb.InFlight(addrB); got != 0 {
		t.Fatalf("InFlight(%q) = %d, want 0", addrB, got)
	}
	if got := lb.InFlight(addrC); got != 0 {
		t.Fatalf("InFlight(%q) = %d, want 0", addrC, got)
	}
}

func TestLeastInFlightBalancerNoBackends(t *testing.T) {
	for _, addrs := range [][]string{nil, {}} {
		lb, err := NewLeastInFlightBalancer(addrs)
		if err != nil {
			t.Fatalf("NewLeastInFlightBalancer(%v) error = %v", addrs, err)
		}
		lease, err := lb.Acquire()
		if !errors.Is(err, ErrNoBackends) || lease != nil {
			t.Fatalf("Acquire() = (%v, %v), want (nil, %v)", lease, err, ErrNoBackends)
		}
	}

	lb, err := NewLeastInFlightBalancer([]string{"127.0.0.1:9001"})
	if err != nil {
		t.Fatal(err)
	}
	if err := lb.Update(nil); err != nil {
		t.Fatalf("Update(nil) error = %v", err)
	}
	if lease, err := lb.Acquire(); !errors.Is(err, ErrNoBackends) || lease != nil {
		t.Fatalf("Acquire() after empty Update = (%v, %v), want (nil, %v)", lease, err, ErrNoBackends)
	}
}

func TestLeastInFlightBalancerRejectsInvalidSnapshotsAtomically(t *testing.T) {
	invalid := []struct {
		name  string
		addrs []string
	}{
		{name: "empty address", addrs: []string{""}},
		{name: "whitespace only", addrs: []string{"   "}},
		{name: "leading whitespace", addrs: []string{" 127.0.0.1:9001"}},
		{name: "trailing whitespace", addrs: []string{"127.0.0.1:9001 "}},
		{name: "duplicate address", addrs: []string{"127.0.0.1:9001", "127.0.0.1:9001"}},
	}

	for _, tc := range invalid {
		t.Run("New/"+tc.name, func(t *testing.T) {
			lb, err := NewLeastInFlightBalancer(tc.addrs)
			if err == nil {
				t.Fatalf("NewLeastInFlightBalancer(%q) = (%v, nil), want error", tc.addrs, lb)
			}
			if lb != nil {
				t.Fatalf("NewLeastInFlightBalancer(%q) returned non-nil balancer on error", tc.addrs)
			}
		})
	}

	lb, err := NewLeastInFlightBalancer([]string{"127.0.0.1:9001", "127.0.0.1:9002"})
	if err != nil {
		t.Fatal(err)
	}
	leaseA := mustAcquireLease(t, lb, "127.0.0.1:9001")
	t.Cleanup(leaseA.Release)

	for _, tc := range invalid {
		t.Run("Update/"+tc.name, func(t *testing.T) {
			if err := lb.Update(tc.addrs); err == nil {
				t.Fatalf("Update(%q) = nil, want error", tc.addrs)
			}
		})
	}

	// 原快照和 in-flight 计数都必须保持：A 仍为 1，所以应选中 B。
	if got := lb.InFlight("127.0.0.1:9001"); got != 1 {
		t.Fatalf("InFlight(A) after failed Update = %d, want 1", got)
	}
	leaseB := mustAcquireLease(t, lb, "127.0.0.1:9002")
	leaseB.Release()
}

func TestLeastInFlightBalancerOwnsSnapshotsAndUsesNewOrder(t *testing.T) {
	addrs := []string{"127.0.0.1:9001", "127.0.0.1:9002"}
	lb, err := NewLeastInFlightBalancer(addrs)
	if err != nil {
		t.Fatal(err)
	}
	addrs[0] = "127.0.0.1:9999"
	leaseA := mustAcquireLease(t, lb, "127.0.0.1:9001")
	leaseA.Release()

	update := []string{"127.0.0.1:9102", "127.0.0.1:9101"}
	if err := lb.Update(update); err != nil {
		t.Fatal(err)
	}
	update[0] = "127.0.0.1:9998"

	// 两个新后端都为 0，必须使用新快照顺序，所以先选 update[0] 的原始值。
	lease := mustAcquireLease(t, lb, "127.0.0.1:9102")
	lease.Release()
}

func TestLeastInFlightBalancerPreservesCountsAcrossUpdates(t *testing.T) {
	const (
		addrA = "127.0.0.1:9001"
		addrB = "127.0.0.1:9002"
	)
	lb, err := NewLeastInFlightBalancer([]string{addrA, addrB})
	if err != nil {
		t.Fatal(err)
	}

	leaseA := mustAcquireLease(t, lb, addrA)
	t.Cleanup(leaseA.Release)
	if err := lb.Update([]string{addrB}); err != nil {
		t.Fatal(err)
	}
	if err := lb.Update([]string{addrA, addrB}); err != nil {
		t.Fatal(err)
	}

	// A 的旧 lease 未释放，重新加入后计数仍为 1；B 为 0，因此选择 B。
	if got := lb.InFlight(addrA); got != 1 {
		t.Fatalf("InFlight(A) after remove/re-add = %d, want 1", got)
	}
	leaseB := mustAcquireLease(t, lb, addrB)
	leaseB.Release()

	leaseA.Release()
	if got := lb.InFlight(addrA); got != 0 {
		t.Fatalf("InFlight(A) after Release = %d, want 0", got)
	}
	leaseNext := mustAcquireLease(t, lb, addrA)
	leaseNext.Release()
}

func TestBackendLeaseReleaseConcurrentIsIdempotent(t *testing.T) {
	const addr = "127.0.0.1:9001"
	lb, err := NewLeastInFlightBalancer([]string{addr})
	if err != nil {
		t.Fatal(err)
	}
	lease := mustAcquireLease(t, lb, addr)

	const releasers = 64
	start := make(chan struct{})
	var wg sync.WaitGroup
	for range releasers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			lease.Release()
		}()
	}
	close(start)
	wg.Wait()

	if got := lb.InFlight(addr); got != 0 {
		t.Fatalf("InFlight() after concurrent Release = %d, want 0", got)
	}

	next := mustAcquireLease(t, lb, addr)
	if got := lb.InFlight(addr); got != 1 {
		t.Fatalf("InFlight() after reacquire = %d, want 1", got)
	}
	next.Release()
}

func TestLeastInFlightBalancerConcurrentAcquireIsBalanced(t *testing.T) {
	backends := []string{
		"127.0.0.1:9001",
		"127.0.0.1:9002",
		"127.0.0.1:9003",
		"127.0.0.1:9004",
	}
	lb, err := NewLeastInFlightBalancer(backends)
	if err != nil {
		t.Fatal(err)
	}

	const workers = 64
	start := make(chan struct{})
	leases := make(chan *BackendLease, workers)
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			lease, err := lb.Acquire()
			if err != nil {
				errs <- err
				return
			}
			leases <- lease
		}()
	}

	close(start)
	wg.Wait()
	close(leases)
	close(errs)

	for err := range errs {
		t.Fatalf("concurrent Acquire() error = %v", err)
	}

	wantPerBackend := workers / len(backends)
	held := make([]*BackendLease, 0, workers)
	for lease := range leases {
		held = append(held, lease)
	}
	for _, addr := range backends {
		if got := lb.InFlight(addr); got != wantPerBackend {
			t.Fatalf("InFlight(%q) = %d, want %d", addr, got, wantPerBackend)
		}
	}

	for _, lease := range held {
		lease.Release()
	}
	for _, addr := range backends {
		if got := lb.InFlight(addr); got != 0 {
			t.Fatalf("InFlight(%q) after releases = %d, want 0", addr, got)
		}
	}
}

func TestLeastInFlightBalancerConcurrentAcquireReleaseAndUpdate(t *testing.T) {
	snapshotA := []string{"127.0.0.1:9001", "127.0.0.1:9002"}
	snapshotB := []string{"127.0.0.1:9002", "127.0.0.1:9003"}
	valid := map[string]bool{
		"127.0.0.1:9001": true,
		"127.0.0.1:9002": true,
		"127.0.0.1:9003": true,
	}
	lb, err := NewLeastInFlightBalancer(snapshotA)
	if err != nil {
		t.Fatal(err)
	}

	start := make(chan struct{})
	errs := make(chan error, 16)
	var wg sync.WaitGroup

	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for range 300 {
				lease, err := lb.Acquire()
				if err != nil {
					errs <- err
					return
				}
				addr := lease.Backend()
				if !valid[addr] {
					errs <- fmt.Errorf("Acquire().Backend() = unknown address %q", addr)
					lease.Release()
					return
				}
				_ = lb.InFlight(addr)
				lease.Release()
			}
		}()
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		for i := range 200 {
			snapshot := snapshotA
			if i%2 == 0 {
				snapshot = snapshotB
			}
			if err := lb.Update(snapshot); err != nil {
				errs <- err
				return
			}
		}
	}()

	close(start)
	wg.Wait()
	close(errs)

	for err := range errs {
		t.Fatalf("concurrent Acquire/Release/Update error = %v", err)
	}
	for addr := range valid {
		if got := lb.InFlight(addr); got != 0 {
			t.Fatalf("InFlight(%q) after all leases released = %d, want 0", addr, got)
		}
	}
}

func mustAcquireLease(t *testing.T, lb *LeastInFlightBalancer, wantAddr string) *BackendLease {
	t.Helper()
	lease, err := lb.Acquire()
	if err != nil {
		t.Fatalf("Acquire() error = %v", err)
	}
	if got := lease.Backend(); got != wantAddr {
		lease.Release()
		t.Fatalf("Acquire().Backend() = %q, want %q", got, wantAddr)
	}
	return lease
}
