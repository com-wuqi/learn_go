package practice

import (
	"errors"
	"fmt"
	"sync"
	"testing"
)

func TestRoundRobinBalancerCyclesInOrder(t *testing.T) {
	addrs := []string{"127.0.0.1:9001", "127.0.0.1:9002", "127.0.0.1:9003"}
	lb, err := NewRoundRobinBalancer(addrs)
	if err != nil {
		t.Fatal(err)
	}

	want := []string{
		"127.0.0.1:9001", "127.0.0.1:9002", "127.0.0.1:9003",
		"127.0.0.1:9001", "127.0.0.1:9002", "127.0.0.1:9003",
	}
	for i, wantAddr := range want {
		got, err := lb.Next()
		if err != nil {
			t.Fatalf("Next() #%d error = %v", i+1, err)
		}
		if got != wantAddr {
			t.Fatalf("Next() #%d = %q, want %q", i+1, got, wantAddr)
		}
	}
}

func TestRoundRobinBalancerNoBackends(t *testing.T) {
	for _, addrs := range [][]string{nil, {}} {
		lb, err := NewRoundRobinBalancer(addrs)
		if err != nil {
			t.Fatalf("NewRoundRobinBalancer(%v) error = %v", addrs, err)
		}
		if got, err := lb.Next(); !errors.Is(err, ErrNoBackends) || got != "" {
			t.Fatalf("Next() = (%q, %v), want (%q, %v)", got, err, "", ErrNoBackends)
		}
	}

	lb, err := NewRoundRobinBalancer([]string{"127.0.0.1:9001"})
	if err != nil {
		t.Fatal(err)
	}
	if err := lb.Update(nil); err != nil {
		t.Fatalf("Update(nil) error = %v", err)
	}
	if got, err := lb.Next(); !errors.Is(err, ErrNoBackends) || got != "" {
		t.Fatalf("Next() after empty Update = (%q, %v), want (%q, %v)", got, err, "", ErrNoBackends)
	}
}

func TestRoundRobinBalancerRejectsInvalidSnapshots(t *testing.T) {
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
			lb, err := NewRoundRobinBalancer(tc.addrs)
			if err == nil {
				t.Fatalf("NewRoundRobinBalancer(%q) = (%v, nil), want error", tc.addrs, lb)
			}
			if lb != nil {
				t.Fatalf("NewRoundRobinBalancer(%q) returned non-nil balancer on error", tc.addrs)
			}
		})
	}

	lb, err := NewRoundRobinBalancer([]string{"127.0.0.1:9001", "127.0.0.1:9002"})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := lb.Next(); err != nil || got != "127.0.0.1:9001" {
		t.Fatalf("first Next() = (%q, %v), want (%q, nil)", got, err, "127.0.0.1:9001")
	}

	for _, tc := range invalid {
		t.Run("Update/"+tc.name, func(t *testing.T) {
			if err := lb.Update(tc.addrs); err == nil {
				t.Fatalf("Update(%q) = nil, want error", tc.addrs)
			}
		})
	}

	// 失败的 Update 不能改变原快照，也不能把已推进的游标重置。
	if got, err := lb.Next(); err != nil || got != "127.0.0.1:9002" {
		t.Fatalf("Next() after failed Update = (%q, %v), want (%q, nil)", got, err, "127.0.0.1:9002")
	}
}

func TestRoundRobinBalancerUpdateStartsFromNewSnapshot(t *testing.T) {
	lb, err := NewRoundRobinBalancer([]string{"127.0.0.1:9001", "127.0.0.1:9002"})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := lb.Next(); err != nil || got != "127.0.0.1:9001" {
		t.Fatalf("Next() = (%q, %v), want (%q, nil)", got, err, "127.0.0.1:9001")
	}

	if err := lb.Update([]string{"127.0.0.1:9101", "127.0.0.1:9102"}); err != nil {
		t.Fatal(err)
	}
	want := []string{"127.0.0.1:9101", "127.0.0.1:9102", "127.0.0.1:9101"}
	for i, wantAddr := range want {
		got, err := lb.Next()
		if err != nil {
			t.Fatalf("Next() after Update #%d error = %v", i+1, err)
		}
		if got != wantAddr {
			t.Fatalf("Next() after Update #%d = %q, want %q", i+1, got, wantAddr)
		}
	}
}

func TestRoundRobinBalancerOwnsSnapshots(t *testing.T) {
	addrs := []string{"127.0.0.1:9001", "127.0.0.1:9002"}
	lb, err := NewRoundRobinBalancer(addrs)
	if err != nil {
		t.Fatal(err)
	}
	addrs[0] = "127.0.0.1:9999"

	if got, err := lb.Next(); err != nil || got != "127.0.0.1:9001" {
		t.Fatalf("Next() after caller mutated constructor slice = (%q, %v), want (%q, nil)",
			got, err, "127.0.0.1:9001")
	}

	update := []string{"127.0.0.1:9101", "127.0.0.1:9102"}
	if err := lb.Update(update); err != nil {
		t.Fatal(err)
	}
	update[0] = "127.0.0.1:9998"
	if got, err := lb.Next(); err != nil || got != "127.0.0.1:9101" {
		t.Fatalf("Next() after caller mutated Update slice = (%q, %v), want (%q, nil)",
			got, err, "127.0.0.1:9101")
	}
}

func TestRoundRobinBalancerConcurrentNextIsBalanced(t *testing.T) {
	backends := []string{
		"127.0.0.1:9001",
		"127.0.0.1:9002",
		"127.0.0.1:9003",
		"127.0.0.1:9004",
	}
	lb, err := NewRoundRobinBalancer(backends)
	if err != nil {
		t.Fatal(err)
	}

	const workers = 64
	const callsPerWorker = 200
	start := make(chan struct{})
	results := make(chan string, workers*callsPerWorker)
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for range callsPerWorker {
				addr, err := lb.Next()
				if err != nil {
					errs <- err
					return
				}
				results <- addr
			}
		}()
	}

	close(start)
	wg.Wait()
	close(results)
	close(errs)

	for err := range errs {
		t.Fatalf("concurrent Next() error = %v", err)
	}

	counts := make(map[string]int, len(backends))
	for addr := range results {
		counts[addr]++
	}
	wantPerBackend := workers * callsPerWorker / len(backends)
	for _, addr := range backends {
		if counts[addr] != wantPerBackend {
			t.Fatalf("backend %q selected %d times, want %d", addr, counts[addr], wantPerBackend)
		}
	}
}

func TestRoundRobinBalancerConcurrentNextAndUpdate(t *testing.T) {
	const oldCount = 200
	const newCount = 200
	oldSnapshot := []string{"127.0.0.1:9001", "127.0.0.1:9002"}
	newSnapshot := []string{"127.0.0.1:9101", "127.0.0.1:9102"}
	valid := make(map[string]bool)
	for _, addr := range append(append([]string(nil), oldSnapshot...), newSnapshot...) {
		valid[addr] = true
	}

	lb, err := NewRoundRobinBalancer(oldSnapshot)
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
			for range 500 {
				addr, err := lb.Next()
				if err != nil {
					errs <- err
					return
				}
				if !valid[addr] {
					errs <- fmt.Errorf("Next() returned unknown backend %q", addr)
					return
				}
			}
		}()
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		for i := range oldCount + newCount {
			snapshot := oldSnapshot
			if i%2 == 0 {
				snapshot = newSnapshot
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
		t.Fatalf("concurrent Next/Update error = %v", err)
	}

	if err := lb.Update([]string{"127.0.0.1:9201"}); err != nil {
		t.Fatal(err)
	}
	if got, err := lb.Next(); err != nil || got != "127.0.0.1:9201" {
		t.Fatalf("final Next() = (%q, %v), want (%q, nil)", got, err, "127.0.0.1:9201")
	}
}
