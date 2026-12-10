package localruntime

import (
	"errors"
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

// landlockABIFor returns the ABI version (0 = unavailable).
func landlockABIFor() int { return landlockABI() }

// ApplyLandlock restricts writes to the given paths while leaving reads and
// execution unrestricted. It must run in the process that will be confined
// (after no_new_privs is set by the caller or here).
func ApplyLandlock(writePaths []string, abi int) error {
	if abi <= 0 {
		abi = landlockABIFor()
	}
	if abi <= 0 {
		return errors.New("landlock unavailable")
	}
	handled := uint64(unix.LANDLOCK_ACCESS_FS_MAKE_CHAR |
		unix.LANDLOCK_ACCESS_FS_MAKE_DIR |
		unix.LANDLOCK_ACCESS_FS_MAKE_REG |
		unix.LANDLOCK_ACCESS_FS_MAKE_SOCK |
		unix.LANDLOCK_ACCESS_FS_MAKE_FIFO |
		unix.LANDLOCK_ACCESS_FS_MAKE_BLOCK |
		unix.LANDLOCK_ACCESS_FS_MAKE_SYM |
		unix.LANDLOCK_ACCESS_FS_REMOVE_DIR |
		unix.LANDLOCK_ACCESS_FS_REMOVE_FILE |
		unix.LANDLOCK_ACCESS_FS_WRITE_FILE)
	if abi >= 2 {
		handled |= unix.LANDLOCK_ACCESS_FS_REFER
	}
	if abi >= 3 {
		handled |= unix.LANDLOCK_ACCESS_FS_TRUNCATE
	}

	attr := struct {
		HandledAccessFS uint64
	}{HandledAccessFS: handled}
	fd, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET,
		uintptr(unsafe.Pointer(&attr)), unsafe.Sizeof(attr), 0)
	if errno != 0 {
		return fmt.Errorf("landlock_create_ruleset: %w", errno)
	}
	ruleset := int(fd)
	defer unix.Close(ruleset)

	for _, p := range writePaths {
		if err := addLandlockPath(ruleset, p, handled); err != nil {
			return err
		}
	}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("no_new_privs: %w", err)
	}
	if _, _, errno := unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, uintptr(ruleset), 0, 0); errno != 0 {
		return fmt.Errorf("landlock_restrict_self: %w", errno)
	}
	return nil
}

func addLandlockPath(ruleset int, path string, access uint64) error {
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return nil // optional device path (e.g. /dev/shm on minimal hosts)
	}
	if err != nil {
		return fmt.Errorf("stat landlock path %q: %w", path, err)
	}
	// Directory-only rights (MAKE_*, REMOVE_*, REFER) are invalid on files;
	// allow only write/truncate for device nodes and regular files.
	if !info.IsDir() {
		access &= unix.LANDLOCK_ACCESS_FS_WRITE_FILE | unix.LANDLOCK_ACCESS_FS_TRUNCATE
	}
	parent, err := unix.Open(path, unix.O_PATH|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("open landlock path %q: %w", path, err)
	}
	defer unix.Close(parent)
	attr := struct {
		AllowedAccessFS uint64
		ParentFD        int32
		_               uint32
	}{AllowedAccessFS: access, ParentFD: int32(parent)}
	if _, _, errno := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE,
		uintptr(ruleset), uintptr(unix.LANDLOCK_RULE_PATH_BENEATH),
		uintptr(unsafe.Pointer(&attr)), 0, 0, 0); errno != 0 {
		return fmt.Errorf("landlock_add_rule %q: %w", path, errno)
	}
	return nil
}

// SetNoNewPrivs sets PR_SET_NO_NEW_PRIVS.
func SetNoNewPrivs() error {
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("no_new_privs: %w", err)
	}
	return nil
}

// DropCapabilities clears the capability sets and the bounding set.
func DropCapabilities() error {
	var hdr unix.CapUserHeader
	hdr.Version = unix.LINUX_CAPABILITY_VERSION_3
	var data [2]unix.CapUserData
	if err := unix.Capget(&hdr, &data[0]); err != nil {
		if unix.Geteuid() != 0 {
			return nil // no privileges to drop
		}
		return fmt.Errorf("capget: %w", err)
	}
	for i := range data {
		data[i].Effective = 0
		data[i].Permitted = 0
		data[i].Inheritable = 0
	}
	if err := unix.Capset(&hdr, &data[0]); err != nil {
		if unix.Geteuid() != 0 {
			return nil
		}
		return fmt.Errorf("capset: %w", err)
	}
	for cap := 0; cap < 64; cap++ {
		_ = unix.Prctl(unix.PR_CAPBSET_DROP, uintptr(cap), 0, 0, 0)
	}
	return nil
}

// InstallSeccompDenylist blocks a small set of dangerous syscalls. It is a
// defense-in-depth layer, not a full allowlist.
func InstallSeccompDenylist() error {
	deny := []uintptr{
		unix.SYS_MOUNT, unix.SYS_UMOUNT2, unix.SYS_PIVOT_ROOT,
		unix.SYS_SETNS, unix.SYS_UNSHARE, unix.SYS_PTRACE,
		unix.SYS_KEXEC_LOAD, unix.SYS_INIT_MODULE, unix.SYS_FINIT_MODULE,
		unix.SYS_DELETE_MODULE, unix.SYS_BPF,
	}
	filter := []unix.SockFilter{
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 0},
	}
	for _, nr := range deny {
		filter = append(filter,
			unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, Jt: 0, Jf: 1, K: uint32(nr)},
			unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: seccompRetErrno(unix.EPERM)},
		)
	}
	filter = append(filter, unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW})

	prog := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	if err := unix.Prctl(unix.PR_SET_SECCOMP, unix.SECCOMP_MODE_FILTER,
		uintptr(unsafe.Pointer(&prog)), 0, 0); err != nil {
		return fmt.Errorf("seccomp: %w", err)
	}
	return nil
}

func seccompRetErrno(errno unix.Errno) uint32 {
	return unix.SECCOMP_RET_ERRNO | (uint32(errno) & unix.SECCOMP_RET_DATA)
}
