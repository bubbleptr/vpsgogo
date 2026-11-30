package agentsetup

import "syscall"

// mntReadOnly is MNT_RDONLY of <sys/mount.h>, which package syscall lacks.
const mntReadOnly = 0x1

// isReadOnlyVolume reports whether path is on a read-only volume, as a
// mounted disk image is. A path it cannot check counts as read-only: no
// prompt is safer than one naming a copy that goes away.
func isReadOnlyVolume(path string) bool {
	var fs syscall.Statfs_t
	if err := syscall.Statfs(path, &fs); err != nil {
		return true
	}
	return fs.Flags&mntReadOnly != 0
}
