//go:build !darwin && !linux

package runtime

import "runtime"

func probeSystemPlatform() SystemMetrics {
	return SystemMetrics{
		NumCPU:         max(1, runtime.NumCPU()),
		LoadRatio:      -1,
		BatteryPercent: -1,
	}
}

func probeStoragePlatform(string) StorageKind {
	return StorageUnknown
}
