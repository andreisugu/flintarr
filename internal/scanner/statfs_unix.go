//go:build unix

package scanner

import "syscall"

func StatDisk(mediaMountRoot string) DiskStats {
	if !IsMounted(mediaMountRoot) {
		return DiskStats{Mounted: false}
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(mediaMountRoot, &st); err != nil || st.Blocks == 0 {
		return DiskStats{Mounted: true}
	}
	total := st.Blocks * uint64(st.Bsize)
	free := st.Bavail * uint64(st.Bsize)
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
