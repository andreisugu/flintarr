//go:build windows

package scanner

import (
	"syscall"
	"unsafe"
)

var (
	kernel32               = syscall.NewLazyDLL("kernel32.dll")
	procGetDiskFreeSpaceEx = kernel32.NewProc("GetDiskFreeSpaceExW")
)

func StatDisk(mediaMountRoot string) DiskStats {
	if !IsMounted(mediaMountRoot) {
		return DiskStats{Mounted: false}
	}
	pathPtr, err := syscall.UTF16PtrFromString(mediaMountRoot)
	if err != nil {
		return DiskStats{Mounted: true}
	}
	var freeAvail, total, totalFree uint64
	ret, _, _ := procGetDiskFreeSpaceEx.Call(
		uintptr(unsafe.Pointer(pathPtr)),
		uintptr(unsafe.Pointer(&freeAvail)),
		uintptr(unsafe.Pointer(&total)),
		uintptr(unsafe.Pointer(&totalFree)),
	)
	if ret == 0 || total == 0 {
		return DiskStats{Mounted: true}
	}
	free := freeAvail
	usedPct := 0
	if total > 0 && free <= total {
		usedPct = int(((total - free) * 100) / total)
	}
	return DiskStats{
		Mounted:    true,
		TotalBytes: total,
		FreeBytes:  free,
		UsedPct:    usedPct,
	}
}
