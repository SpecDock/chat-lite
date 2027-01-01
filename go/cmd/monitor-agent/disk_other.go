//go:build !linux

package main

func collectDisk() DiskStats {
	return DiskStats{}
}
