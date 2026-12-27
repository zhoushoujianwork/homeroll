package runtime

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAdaptiveSlowStartAndRampUp(t *testing.T) {
	for _, stor := range []StorageKind{StorageSSD, StorageExternal} {
		t.Run(string(stor), func(t *testing.T) {
			now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
			lim := NewAdaptiveLimiter(AdaptiveOptions{
				Kind:       WorkloadLocalAuto,
				TotalItems: 200,
				ProbeSystem: func() SystemMetrics {
					return SystemMetrics{NumCPU: 12, Load1m: 2.0, LoadRatio: 2.0 / 12.0, BatteryPercent: -1}
				},
				ProbeStorage: func(string) StorageKind { return stor },
				Now:          func() time.Time { return now },
				EvalInterval: 1500 * time.Millisecond,
			})

			snap := lim.Snapshot()
			if snap.Concurrency != 1 || snap.MaxConcurrency != 6 || snap.StorageKind != stor || snap.Reason != ReasonProbing {
				t.Fatalf("unexpected initial snapshot: %+v", snap)
			}

			// Step 1 -> 2 -> 3 -> 4 -> 5 -> 6 with improving throughput.
			for want := 2; want <= 6; want++ {
				if err := lim.Acquire(context.Background()); err != nil {
					t.Fatal(err)
				}
				lim.Release(10<<20, 200*time.Millisecond, nil)
				now = now.Add(1600 * time.Millisecond)
				if err := lim.Acquire(context.Background()); err != nil {
					t.Fatal(err)
				}
				lim.Release(int64(want)*(10<<20), 200*time.Millisecond, nil)
				snap = lim.Snapshot()
				if snap.Concurrency != want || snap.Reason != ReasonScalingUp {
					t.Fatalf("want concurrency=%d scaling_up, got %+v", want, snap)
				}
			}

			// Next healthy window at ceiling transitions to optimal.
			now = now.Add(1600 * time.Millisecond)
			if err := lim.Acquire(context.Background()); err != nil {
				t.Fatal(err)
			}
			lim.Release(80<<20, 100*time.Millisecond, nil)
			snap = lim.Snapshot()
			if snap.Concurrency != 6 || snap.Reason != ReasonOptimal {
				t.Fatalf("want concurrency=6 optimal, got %+v", snap)
			}
		})
	}
}

func TestAdaptiveContentionDetectionAndRecovery(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	lim := NewAdaptiveLimiter(AdaptiveOptions{
		Kind:       WorkloadLocalAuto,
		TotalItems: 200,
		ProbeSystem: func() SystemMetrics {
			return SystemMetrics{NumCPU: 12, Load1m: 1.5, LoadRatio: 0.125, BatteryPercent: -1}
		},
		ProbeStorage: func(string) StorageKind { return StorageExternal },
		Now:          func() time.Time { return now },
		EvalInterval: 1500 * time.Millisecond,
	})

	// Window 1: 40 MiB in 2s -> 20 MiB/s -> steps 1 -> 2.
	now = now.Add(2 * time.Second)
	lim.Release(40<<20, 100*time.Millisecond, nil)
	if snap := lim.Snapshot(); snap.Concurrency != 2 || snap.Reason != ReasonScalingUp {
		t.Fatalf("expected scale up to 2, got %+v", snap)
	}

	// Window 2: 80 MiB in 2s -> 40 MiB/s -> steps 2 -> 3.
	now = now.Add(2 * time.Second)
	lim.Release(80<<20, 100*time.Millisecond, nil)
	if snap := lim.Snapshot(); snap.Concurrency != 3 || snap.Reason != ReasonScalingUp {
		t.Fatalf("expected scale up to 3, got %+v", snap)
	}

	// Window 3: throughput regresses to 20 MiB in 2s (10 MiB/s < 40*0.80) -> io_contention, step back to 2.
	now = now.Add(2 * time.Second)
	lim.Release(20<<20, 100*time.Millisecond, nil)
	if snap := lim.Snapshot(); snap.Concurrency != 2 || snap.Reason != ReasonIOContention {
		t.Fatalf("expected contention backdown to 2, got %+v", snap)
	}

	// Window 4 (within 60s): stays capped at 2 with io_contention.
	now = now.Add(10 * time.Second)
	lim.Release(60<<20, 100*time.Millisecond, nil)
	if snap := lim.Snapshot(); snap.Concurrency != 2 || snap.Reason != ReasonIOContention {
		t.Fatalf("expected contention cap to hold at 2, got %+v", snap)
	}

	// Window 5 (after 60s): contention cap expires and probes up to 3 again.
	now = now.Add(61 * time.Second)
	lim.Release(60<<20, 100*time.Millisecond, nil)
	if snap := lim.Snapshot(); snap.Concurrency != 3 || snap.Reason != ReasonScalingUp {
		t.Fatalf("expected recovery after 60s contention window, got %+v", snap)
	}
}

func TestAdaptiveHighLoadBatteryCoRunningAndErrors(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	metrics := SystemMetrics{NumCPU: 12, Load1m: 2.0, LoadRatio: 2.0 / 12.0, BatteryPercent: 90}
	otherJobs := 0

	lim := NewAdaptiveLimiter(AdaptiveOptions{
		Kind:            WorkloadLocalManual,
		TotalItems:      100,
		OtherActiveJobs: func() int { return otherJobs },
		ProbeSystem:     func() SystemMetrics { return metrics },
		ProbeStorage:    func(string) StorageKind { return StorageSSD },
		Now:             func() time.Time { return now },
		EvalInterval:    1500 * time.Millisecond,
	})

	// Manual SSD on 12-core: ceiling=8, initial=2.
	if snap := lim.Snapshot(); snap.Concurrency != 2 || snap.MaxConcurrency != 8 {
		t.Fatalf("unexpected manual initial snapshot: %+v", snap)
	}

	// Ramp up to 6.
	for want := 3; want <= 6; want++ {
		now = now.Add(2 * time.Second)
		lim.Release(int64(want)*(10<<20), 100*time.Millisecond, nil)
		if snap := lim.Snapshot(); snap.Concurrency != want {
			t.Fatalf("want %d, got %+v", want, snap)
		}
	}

	// Moderate-high load (>= 0.90): cap at ceiling/2 = 4.
	metrics.LoadRatio = 0.95
	now = now.Add(2 * time.Second)
	lim.Release(30<<20, 100*time.Millisecond, nil)
	if snap := lim.Snapshot(); snap.Concurrency != 4 || snap.Reason != ReasonHighLoad {
		t.Fatalf("expected high_load cap at 4, got %+v", snap)
	}

	// Extreme load (>= 1.15): hard cap at 1.
	metrics.LoadRatio = 1.20
	now = now.Add(2 * time.Second)
	lim.Release(30<<20, 100*time.Millisecond, nil)
	if snap := lim.Snapshot(); snap.Concurrency != 1 || snap.Reason != ReasonHighLoad {
		t.Fatalf("expected high_load hard cap at 1, got %+v", snap)
	}

	// Recover load, ramp up to 4.
	metrics.LoadRatio = 0.20
	for want := 2; want <= 4; want++ {
		now = now.Add(2 * time.Second)
		lim.Release(30<<20, 100*time.Millisecond, nil)
	}
	if snap := lim.Snapshot(); snap.Concurrency != 4 {
		t.Fatalf("expected recovery to 4, got %+v", snap)
	}

	// Co-running job active: cap at 2.
	otherJobs = 1
	now = now.Add(2 * time.Second)
	lim.Release(30<<20, 100*time.Millisecond, nil)
	if snap := lim.Snapshot(); snap.Concurrency != 2 || snap.Reason != ReasonCoRunning {
		t.Fatalf("expected co_running cap at 2, got %+v", snap)
	}

	// Clear co-running, climb to 3, then test battery saver.
	otherJobs = 0
	now = now.Add(2 * time.Second)
	lim.Release(30<<20, 100*time.Millisecond, nil)
	if snap := lim.Snapshot(); snap.Concurrency != 3 {
		t.Fatalf("expected 3, got %+v", snap)
	}

	metrics.OnBattery = true
	metrics.BatteryPercent = 70
	now = now.Add(2 * time.Second)
	lim.Release(30<<20, 100*time.Millisecond, nil)
	if snap := lim.Snapshot(); snap.Concurrency != 2 || snap.Reason != ReasonBatterySaver {
		t.Fatalf("expected battery_saver cap at 2, got %+v", snap)
	}

	metrics.BatteryPercent = 20
	now = now.Add(2 * time.Second)
	lim.Release(30<<20, 100*time.Millisecond, nil)
	if snap := lim.Snapshot(); snap.Concurrency != 1 || snap.Reason != ReasonBatterySaver {
		t.Fatalf("expected low-battery cap at 1, got %+v", snap)
	}

	// Back to AC, ramp to 3, then hit an I/O error -> immediate step down to 2 with io_error.
	metrics.OnBattery = false
	metrics.BatteryPercent = 95
	for want := 2; want <= 3; want++ {
		now = now.Add(2 * time.Second)
		lim.Release(30<<20, 100*time.Millisecond, nil)
	}
	if snap := lim.Snapshot(); snap.Concurrency != 3 {
		t.Fatalf("expected 3 before error, got %+v", snap)
	}

	// context.Canceled must NOT trigger io_error penalty.
	lim.Release(0, 10*time.Millisecond, context.Canceled)
	if snap := lim.Snapshot(); snap.Concurrency != 3 {
		t.Fatalf("context.Canceled should not penalize concurrency: %+v", snap)
	}

	// Real I/O error steps down immediately.
	lim.Release(0, 10*time.Millisecond, errors.New("disk timeout"))
	if snap := lim.Snapshot(); snap.Concurrency != 2 || snap.Reason != ReasonIOError {
		t.Fatalf("expected io_error backdown to 2, got %+v", snap)
	}
}

func TestAdaptiveConcurrentAcquireReleaseAndResize(t *testing.T) {
	var loadRatio atomic.Int64 // stored as milli-ratio
	loadRatio.Store(100)       // 0.10

	lim := NewAdaptiveLimiter(AdaptiveOptions{
		Kind:       WorkloadLocalAuto,
		TotalItems: 500,
		ProbeSystem: func() SystemMetrics {
			return SystemMetrics{
				NumCPU:         12,
				LoadRatio:      float64(loadRatio.Load()) / 1000.0,
				BatteryPercent: -1,
			}
		},
		ProbeStorage: func(string) StorageKind { return StorageSSD },
		EvalInterval: 10 * time.Millisecond,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var (
		wg          sync.WaitGroup
		inFlight    atomic.Int32
		maxObserved atomic.Int32
		completed   atomic.Int32
	)

	const totalTasks = 48
	for i := 0; i < totalTasks; i++ {
		if err := lim.Acquire(ctx); err != nil {
			t.Fatalf("acquire %d: %v", i, err)
		}
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			cur := inFlight.Add(1)
			for {
				prev := maxObserved.Load()
				if cur <= prev || maxObserved.CompareAndSwap(prev, cur) {
					break
				}
			}
			if idx == 24 {
				loadRatio.Store(1200) // Trigger live scale-down mid-flight
			}
			time.Sleep(6 * time.Millisecond)
			inFlight.Add(-1)
			done := int(completed.Add(1))
			lim.SetRemaining(totalTasks - done)
			lim.Release(20<<20, 6*time.Millisecond, nil)
		}(i)
	}
	wg.Wait()

	if completed.Load() != totalTasks {
		t.Fatalf("completed=%d, want %d", completed.Load(), totalTasks)
	}
	if maxObserved.Load() < 2 {
		t.Fatalf("expected live scale-up concurrency >= 2, maxObserved=%d", maxObserved.Load())
	}
	if maxObserved.Load() > int32(lim.Max()) {
		t.Fatalf("exceeded ceiling: maxObserved=%d > max=%d", maxObserved.Load(), lim.Max())
	}

	// Verify Acquire honours cancellation while blocked at capacity.
	limCap := NewAdaptiveLimiter(AdaptiveOptions{
		Kind:         WorkloadLocalAuto,
		TotalItems:   10,
		ProbeSystem:  func() SystemMetrics { return SystemMetrics{NumCPU: 4, LoadRatio: 0.1, BatteryPercent: -1} },
		ProbeStorage: func(string) StorageKind { return StorageSSD },
	})
	if err := limCap.Acquire(context.Background()); err != nil {
		t.Fatal(err)
	}
	cancelCtx, cancelWait := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancelWait()
	if err := limCap.Acquire(cancelCtx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline exceeded while blocked, got %v", err)
	}
	limCap.Release(0, 0, nil)
}

func TestHubActiveJobCount(t *testing.T) {
	hub := NewHub()
	j1, _, _ := hub.StartJob("scan", "A", "/a")
	j2, _, _ := hub.StartJob("archive_align", "B", "/b")
	if got := hub.ActiveJobCount(""); got != 2 {
		t.Fatalf("ActiveJobCount(\"\") = %d, want 2", got)
	}
	if got := hub.ActiveJobCount(j1.ID); got != 1 {
		t.Fatalf("ActiveJobCount(j1) = %d, want 1", got)
	}
	hub.FinishJob(j2.ID, JobCompleted, "", nil)
	if got := hub.ActiveJobCount(j1.ID); got != 0 {
		t.Fatalf("ActiveJobCount(j1) after finish = %d, want 0", got)
	}
}
