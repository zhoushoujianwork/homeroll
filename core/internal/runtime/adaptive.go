package runtime

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"time"
)

type WorkloadKind string

const (
	WorkloadLocalAuto   WorkloadKind = "local_auto"
	WorkloadLocalManual WorkloadKind = "local_manual"
	WorkloadCloudS3     WorkloadKind = "cloud_s3"
	WorkloadMetadata    WorkloadKind = "metadata"
)

type StorageKind string

const (
	StorageSSD      StorageKind = "ssd"
	StorageHDD      StorageKind = "hdd"
	StorageExternal StorageKind = "external"
	StorageNetwork  StorageKind = "network"
	StorageCloud    StorageKind = "cloud"
	StorageUnknown  StorageKind = "unknown"
)

const (
	ReasonProbing      = "probing"
	ReasonScalingUp    = "scaling_up"
	ReasonOptimal      = "optimal"
	ReasonHighLoad     = "high_load"
	ReasonBatterySaver = "battery_saver"
	ReasonIOContention = "io_contention"
	ReasonIOError      = "io_error"
	ReasonCoRunning    = "co_running"
)

const (
	defaultEvalInterval      = 1500 * time.Millisecond
	evalMinItems             = 2
	evalMinBytes       int64 = 16 << 20
	contentionMinBytes int64 = 4 << 20
	contentionWindow         = 60 * time.Second
)

type SystemMetrics struct {
	NumCPU         int
	Load1m         float64
	LoadRatio      float64
	OnBattery      bool
	BatteryPercent int
	LowPower       bool
}

type PacingSnapshot struct {
	Concurrency    int         `json:"concurrency"`
	MaxConcurrency int         `json:"max_concurrency"`
	StorageKind    StorageKind `json:"storage_kind,omitempty"`
	Reason         string      `json:"pacing_reason,omitempty"`
}

type AdaptiveOptions struct {
	Kind            WorkloadKind
	TargetPath      string
	TotalItems      int
	OtherActiveJobs func() int
	ProbeSystem     func() SystemMetrics
	ProbeStorage    func(string) StorageKind
	Now             func() time.Time
	EvalInterval    time.Duration
}

// AdaptiveLimiter dynamically adjusts worker concurrency using hardware/power/load
// probes and AIMD throughput-contention feedback.
type AdaptiveLimiter struct {
	mu              sync.Mutex
	notify          chan struct{}
	kind            WorkloadKind
	storage         StorageKind
	ceiling         int
	effectiveMax    int
	current         int
	inFlight        int
	reason          string
	totalItems      int
	completedItems  int
	remainingSet    bool
	remainingValue  int
	evalInterval    time.Duration
	otherActiveJobs func() int
	probeSystem     func() SystemMetrics
	now             func() time.Time

	metrics         SystemMetrics
	lastProbe       time.Time
	windowStart     time.Time
	windowItems     int
	windowBytes     int64
	prevBytesPerSec float64
	prevWindowBytes int64
	lastStep        int
	contentionCap   int
	contentionUntil time.Time
	evaluating      bool
}

func NewAdaptiveLimiter(opts AdaptiveOptions) *AdaptiveLimiter {
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	probeSys := opts.ProbeSystem
	if probeSys == nil {
		probeSys = probeSystemPlatform
	}
	probeStor := opts.ProbeStorage
	if probeStor == nil {
		probeStor = probeStoragePlatform
	}
	evalInterval := opts.EvalInterval
	if evalInterval <= 0 {
		evalInterval = defaultEvalInterval
	}

	metrics := probeSys()
	if metrics.NumCPU <= 0 {
		metrics.NumCPU = max(1, runtime.NumCPU())
	}

	var storage StorageKind
	if opts.Kind == WorkloadCloudS3 && opts.ProbeStorage == nil {
		storage = StorageCloud
	} else {
		storage = probeStor(opts.TargetPath)
		if storage == "" {
			storage = StorageUnknown
		}
	}

	ceiling := computeBaseCeiling(opts.Kind, storage, metrics.NumCPU)
	otherActive := 0
	if opts.OtherActiveJobs != nil {
		otherActive = opts.OtherActiveJobs()
	}

	now := nowFn()
	l := &AdaptiveLimiter{
		notify:          make(chan struct{}),
		kind:            opts.Kind,
		storage:         storage,
		ceiling:         ceiling,
		totalItems:      max(0, opts.TotalItems),
		evalInterval:    evalInterval,
		otherActiveJobs: opts.OtherActiveJobs,
		probeSystem:     probeSys,
		now:             nowFn,
		metrics:         metrics,
		lastProbe:       now,
		windowStart:     now,
	}

	effMax, capReason := l.computeEffectiveCapLocked(metrics, otherActive, now)
	l.effectiveMax = effMax
	l.current = computeInitialConcurrency(opts.Kind, storage, l.totalItems, effMax)
	switch {
	case capReason != "" && l.current >= effMax:
		l.reason = capReason
	case l.current < effMax:
		l.reason = ReasonProbing
	default:
		l.reason = ReasonOptimal
	}
	return l
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func computeBaseCeiling(kind WorkloadKind, storage StorageKind, numCPU int) int {
	if numCPU < 1 {
		numCPU = 1
	}
	switch kind {
	case WorkloadLocalAuto:
		switch storage {
		case StorageHDD:
			return 2
		case StorageNetwork:
			return 3
		default:
			return clampInt(numCPU/2, 2, 6)
		}
	case WorkloadLocalManual:
		switch storage {
		case StorageHDD:
			return 2
		case StorageNetwork:
			return 3
		default:
			return clampInt(numCPU*2/3, 2, 8)
		}
	case WorkloadCloudS3:
		return 6
	case WorkloadMetadata:
		switch storage {
		case StorageHDD:
			return 2
		case StorageNetwork:
			return 3
		default:
			return clampInt(numCPU*2/3, 2, 8)
		}
	default:
		return clampInt(numCPU/2, 2, 4)
	}
}

func computeInitialConcurrency(kind WorkloadKind, storage StorageKind, totalItems, effMax int) int {
	if effMax < 1 {
		return 1
	}
	var initVal int
	switch kind {
	case WorkloadLocalAuto:
		// Slow-start: zero startup spike, keeps small 1-2 item queues and reserve-edge tests deterministic.
		initVal = 1
	case WorkloadLocalManual, WorkloadMetadata:
		if (totalItems > 0 && totalItems <= 2) || storage == StorageHDD {
			initVal = 1
		} else {
			initVal = min(2, effMax)
		}
	case WorkloadCloudS3:
		if totalItems > 0 && totalItems <= 2 {
			initVal = 1
		} else {
			initVal = min(2, effMax)
		}
	default:
		initVal = 1
	}
	return clampInt(initVal, 1, effMax)
}

func (l *AdaptiveLimiter) computeEffectiveCapLocked(m SystemMetrics, otherActive int, now time.Time) (int, string) {
	capVal := l.ceiling
	if capVal < 1 {
		capVal = 1
	}
	capReason := ""
	tighten := func(limit int, why string) {
		if limit < 1 {
			limit = 1
		}
		if limit < capVal {
			capVal = limit
			capReason = why
		}
	}

	if m.LoadRatio >= 1.15 {
		tighten(1, ReasonHighLoad)
	} else if m.LoadRatio >= 0.90 {
		tighten(max(1, l.ceiling/2), ReasonHighLoad)
	}

	if m.LowPower || (m.OnBattery && m.BatteryPercent >= 0 && m.BatteryPercent <= 25) {
		tighten(1, ReasonBatterySaver)
	} else if m.OnBattery {
		tighten(2, ReasonBatterySaver)
	}

	if l.contentionCap > 0 && now.Before(l.contentionUntil) {
		tighten(l.contentionCap, ReasonIOContention)
	}

	if otherActive > 0 {
		tighten(2, ReasonCoRunning)
	}

	return capVal, capReason
}

func (l *AdaptiveLimiter) signalLocked() {
	if l.notify != nil {
		close(l.notify)
		l.notify = make(chan struct{})
	}
}

func (l *AdaptiveLimiter) remainingLocked() int {
	if l.remainingSet {
		return l.remainingValue
	}
	if l.totalItems > 0 {
		return max(0, l.totalItems-l.completedItems)
	}
	return l.current + 1
}

// Max returns the workload+storage concurrency ceiling for pool sizing.
func (l *AdaptiveLimiter) Max() int {
	if l == nil {
		return 1
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.ceiling
}

// Snapshot returns the current concurrency, ceiling, storage kind, and pacing reason.
func (l *AdaptiveLimiter) Snapshot() PacingSnapshot {
	if l == nil {
		return PacingSnapshot{Concurrency: 1, MaxConcurrency: 1}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return PacingSnapshot{
		Concurrency:    l.current,
		MaxConcurrency: l.ceiling,
		StorageKind:    l.storage,
		Reason:         l.reason,
	}
}

// SetRemaining updates the remaining item count so the limiter avoids scaling up
// past the remaining queue tail.
func (l *AdaptiveLimiter) SetRemaining(n int) {
	if l == nil {
		return
	}
	if n < 0 {
		n = 0
	}
	l.mu.Lock()
	l.remainingSet = true
	l.remainingValue = n
	l.mu.Unlock()
}

// Acquire blocks until a worker slot is available within the current dynamic limit
// or ctx is cancelled.
func (l *AdaptiveLimiter) Acquire(ctx context.Context) error {
	if l == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		l.mu.Lock()
		if l.inFlight < l.current {
			l.inFlight++
			l.mu.Unlock()
			return nil
		}
		ch := l.notify
		l.mu.Unlock()

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ch:
		}
	}
}

// Release frees one worker slot, records throughput/error feedback, and triggers
// AIMD concurrency adjustment when an evaluation window completes or an error occurs.
func (l *AdaptiveLimiter) Release(bytes int64, _ time.Duration, err error) {
	if l == nil {
		return
	}
	now := l.now()

	l.mu.Lock()
	if l.inFlight > 0 {
		l.inFlight--
	}
	l.completedItems++

	if err != nil && !errors.Is(err, context.Canceled) {
		l.current = max(1, l.current-1)
		l.reason = ReasonIOError
		l.lastStep = -1
		l.windowStart = now
		l.windowItems = 0
		l.windowBytes = 0
		l.signalLocked()
		l.mu.Unlock()
		return
	}

	if err == nil {
		l.windowItems++
		if bytes > 0 {
			l.windowBytes += bytes
		}
	}

	elapsed := now.Sub(l.windowStart)
	shouldEval := !l.evaluating && elapsed >= l.evalInterval && (l.windowItems >= evalMinItems || l.windowBytes >= evalMinBytes)
	if !shouldEval {
		l.signalLocked()
		l.mu.Unlock()
		return
	}

	// Perform system/job probes outside the mutex so waiting workers are never blocked.
	l.evaluating = true
	winBytes := l.windowBytes
	l.signalLocked()
	l.mu.Unlock()

	metrics := l.probeSystem()
	if metrics.NumCPU <= 0 {
		metrics.NumCPU = max(1, runtime.NumCPU())
	}
	otherActive := 0
	if l.otherActiveJobs != nil {
		otherActive = l.otherActiveJobs()
	}
	evalNow := l.now()

	l.mu.Lock()
	l.evaluating = false
	l.metrics = metrics
	l.lastProbe = evalNow

	if l.contentionCap > 0 && !evalNow.Before(l.contentionUntil) {
		l.contentionCap = 0
	}

	effMax, capReason := l.computeEffectiveCapLocked(metrics, otherActive, evalNow)
	l.effectiveMax = effMax

	var bytesPerSec float64
	if secs := elapsed.Seconds(); secs > 0 {
		bytesPerSec = float64(winBytes) / secs
	}

	switch {
	case l.current > effMax:
		l.current = effMax
		l.lastStep = -1
		if capReason != "" {
			l.reason = capReason
		} else {
			l.reason = ReasonOptimal
		}
	case l.lastStep > 0 && winBytes >= contentionMinBytes && l.prevWindowBytes >= contentionMinBytes && bytesPerSec < l.prevBytesPerSec*0.80:
		l.current = max(1, l.current-1)
		l.contentionCap = l.current
		l.contentionUntil = evalNow.Add(contentionWindow)
		l.effectiveMax = min(l.effectiveMax, l.contentionCap)
		l.lastStep = -1
		l.reason = ReasonIOContention
	case l.current < effMax && (metrics.LoadRatio < 0 || metrics.LoadRatio < 0.70) && l.remainingLocked() > l.current:
		l.prevBytesPerSec = bytesPerSec
		l.prevWindowBytes = winBytes
		l.current++
		l.lastStep = +1
		l.reason = ReasonScalingUp
	default:
		l.lastStep = 0
		if winBytes > 0 {
			l.prevBytesPerSec = bytesPerSec
			l.prevWindowBytes = winBytes
		}
		switch {
		case capReason != "" && l.current >= effMax:
			l.reason = capReason
		case metrics.LoadRatio >= 0.70 && l.current < effMax:
			l.reason = ReasonHighLoad
		default:
			l.reason = ReasonOptimal
		}
	}

	l.windowStart = evalNow
	l.windowItems = 0
	l.windowBytes = 0
	l.signalLocked()
	l.mu.Unlock()
}

type adaptiveLimiterKey struct{}

// WithAdaptiveLimiter attaches an AdaptiveLimiter to ctx.
func WithAdaptiveLimiter(ctx context.Context, l *AdaptiveLimiter) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, adaptiveLimiterKey{}, l)
}

// AdaptiveLimiterFromContext retrieves an AdaptiveLimiter from ctx, if any.
func AdaptiveLimiterFromContext(ctx context.Context) *AdaptiveLimiter {
	if ctx == nil {
		return nil
	}
	l, _ := ctx.Value(adaptiveLimiterKey{}).(*AdaptiveLimiter)
	return l
}
