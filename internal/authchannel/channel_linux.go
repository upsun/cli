package authchannel

import "golang.org/x/sys/unix"

func socketPeerPID(fd int) (int, error) {
	cred, err := unix.GetsockoptUcred(fd, unix.SOL_SOCKET, unix.SO_PEERCRED)
	if err != nil {
		return 0, err
	}
	return int(cred.Pid), nil
}

// Magic numbers of cluster filesystems that are not in x/sys/unix.
const (
	lustreSuperMagic = 0x0bd00bd0
	gpfsSuperMagic   = 0x47504653
	beegfsSuperMagic = 0x19830326
)

// isNetworkFS reports whether dir is on a network filesystem.
func isNetworkFS(dir string) bool {
	var st unix.Statfs_t
	if unix.Statfs(dir, &st) != nil {
		return false
	}
	switch uint32(st.Type) { //nolint:gosec // G115: the magic numbers are 32-bit.
	case unix.NFS_SUPER_MAGIC, unix.SMB_SUPER_MAGIC, unix.SMB2_SUPER_MAGIC, unix.CIFS_SUPER_MAGIC,
		unix.AFS_SUPER_MAGIC, unix.CEPH_SUPER_MAGIC, lustreSuperMagic, gpfsSuperMagic, beegfsSuperMagic:
		return true
	}
	return false
}
