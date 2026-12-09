// Package localruntime implements the opt-in local execution backend
// (ADR 0004): capability detection, per-agent identity allocation and, in
// later milestones, namespaces, confinement, supervision and a base rootfs.
package localruntime

import (
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"runtime"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// DefaultUIDRange is the reserved rootful UID/GID range for local agents.
const DefaultUIDRangeStart = 200000
const DefaultUIDRangeEnd = 299999

// Capabilities is the probed feature set of the local host.
type Capabilities struct {
	Kernel             string          `json:"kernel"`
	Rootful            bool            `json:"rootful"`
	UserNamespaces     bool            `json:"user_namespaces"`
	MaxUserNamespaces  int             `json:"max_user_namespaces"`
	UnprivilegedUserns *bool           `json:"unprivileged_userns,omitempty"`
	SubUID             bool            `json:"subuid"`
	SubGID             bool            `json:"subgid"`
	NewUIDMap          bool            `json:"newuidmap"`
	NewGIDMap          bool            `json:"newgidmap"`
	CgroupV2           bool            `json:"cgroup_v2"`
	CgroupControllers  []string        `json:"cgroup_controllers,omitempty"`
	LandlockABI        int             `json:"landlock_abi"`
	Seccomp            bool            `json:"seccomp"`
	Tools              map[string]bool `json:"tools"`
	Warnings           []string        `json:"warnings,omitempty"`
}

// Detect probes the current host. It never changes state and never requires
// privileges.
func Detect() Capabilities {
	c := Capabilities{
		Kernel:  kernelRelease(),
		Rootful: os.Geteuid() == 0,
		Tools:   map[string]bool{},
	}

	if n, err := readInt("/proc/sys/user/max_user_namespaces"); err == nil {
		c.MaxUserNamespaces = n
		c.UserNamespaces = n > 0
	}
	if b, err := os.ReadFile("/proc/sys/kernel/unprivileged_userns_clone"); err == nil {
		v := strings.TrimSpace(string(b)) != "0"
		c.UnprivilegedUserns = &v
	}
	c.SubUID = hasSubID("/etc/subuid", os.Getuid())
	c.SubGID = hasSubID("/etc/subgid", os.Getgid())
	c.NewUIDMap = hasTool("newuidmap")
	c.NewGIDMap = hasTool("newgidmap")
	c.CgroupV2, c.CgroupControllers = cgroupV2()
	c.LandlockABI = landlockABI()
	c.Seccomp = fileExists("/proc/sys/kernel/seccomp/actions_avail")

	for _, t := range []string{"ip", "nft", "slirp4netns", "pasta", "setpriv", "unshare"} {
		c.Tools[t] = hasTool(t)
	}

	if !c.UserNamespaces {
		c.Warnings = append(c.Warnings, "user namespaces are disabled")
	}
	if !c.CgroupV2 {
		c.Warnings = append(c.Warnings, "cgroup v2 is not mounted")
	} else if !contains(c.CgroupControllers, "memory") || !contains(c.CgroupControllers, "pids") {
		c.Warnings = append(c.Warnings, "cgroup v2 lacks memory/pids controllers")
	}
	if c.LandlockABI == 0 {
		c.Warnings = append(c.Warnings, "Landlock is unavailable")
	}
	if !c.Seccomp {
		c.Warnings = append(c.Warnings, "seccomp metadata is unavailable")
	}
	if !c.NewUIDMap || !c.NewGIDMap {
		c.Warnings = append(c.Warnings, "newuidmap/newgidmap missing (rootless multi-ID mapping unavailable)")
	}
	if !c.Tools["slirp4netns"] && !c.Tools["pasta"] {
		c.Warnings = append(c.Warnings, "no rootless networking tool (slirp4netns/pasta)")
	}
	return c
}

// Ready reports whether the requested isolation level can be provided.
func (c Capabilities) Ready(isolation string) error {
	if c.LandlockABI == 0 {
		return fmt.Errorf("Landlock is unavailable (kernel %s)", c.Kernel)
	}
	if !c.Seccomp {
		return fmt.Errorf("seccomp is unavailable")
	}
	if !c.CgroupV2 {
		return fmt.Errorf("cgroup v2 is required for resource limits")
	}
	switch isolation {
	case "", "rootful":
		if !c.Rootful {
			return fmt.Errorf("rootful local mode requires euid 0")
		}
		return nil
	case "rootless":
		if !c.UserNamespaces {
			return fmt.Errorf("user namespaces are disabled")
		}
		if !c.NewUIDMap || !c.NewGIDMap {
			return fmt.Errorf("rootless local mode requires newuidmap/newgidmap")
		}
		if !c.SubUID || !c.SubGID {
			return fmt.Errorf("rootless local mode requires subuid/subgid entries")
		}
		return nil
	default:
		return fmt.Errorf("unknown isolation %q", isolation)
	}
}

func kernelRelease() string {
	var u unix.Utsname
	if err := unix.Uname(&u); err != nil {
		return runtime.GOOS
	}
	return strings.TrimRight(string(u.Release[:]), "\x00")
}

func readInt(path string) (int, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(b)))
}

func hasTool(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func hasSubID(path string, id int) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	prefixes := []string{strconv.Itoa(id) + ":"}
	if u, err := user.Current(); err == nil && u.Username != "" {
		prefixes = append(prefixes, u.Username+":")
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		for _, p := range prefixes {
			if strings.HasPrefix(line, p) {
				return true
			}
		}
	}
	return false
}

func cgroupV2() (bool, []string) {
	var st unix.Statfs_t
	if err := unix.Statfs("/sys/fs/cgroup", &st); err != nil {
		return false, nil
	}
	if st.Type != unix.CGROUP2_SUPER_MAGIC {
		return false, nil
	}
	b, err := os.ReadFile("/sys/fs/cgroup/cgroup.controllers")
	if err != nil {
		return true, nil
	}
	return true, strings.Fields(string(b))
}

// landlockABI probes the Landlock ABI without creating a ruleset. Kernel
// 5.13+ returns the ABI version; ENOSYS/EOPNOTSUPP means unavailable.
func landlockABI() int {
	abi, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, unix.LANDLOCK_CREATE_RULESET_VERSION)
	if errno != 0 {
		return 0
	}
	return int(abi)
}

func contains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}
