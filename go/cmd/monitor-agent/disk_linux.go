//go:build linux

package main

import (
	"math"
	"syscall"
)

func collectDisk() DiskStats {
	var stat syscall.Statfs_t
	if err := syscall.Statfs("/", &stat); err != nil {
		return DiskStats{}
	}
	bsize := uint64(stat.Bsize)
	total := stat.Blocks * bsize
	free := stat.Bfree * bsize
	avail := stat.Bavail * bsize
	used := uint64(0)
	if total > free {
		used = total - free
	}
	pct := 0.0
	if used+avail > 0 {
		pct = float64(used) / float64(used+avail) * 100
	}
	return DiskStats{
		Total: total, Used: used, Available: avail,
		UsagePercent: math.Round(pct*10) / 10,
	}
}
