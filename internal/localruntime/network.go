package localruntime

import (
	"errors"
	"fmt"

	"golang.org/x/sys/unix"
)

// Network profiles for the local backend. The empty profile defaults to
// "offline" for local agents: there is no host network path.
const (
	NetworkOffline      = "offline"
	NetworkBrokerOnly   = "broker-only"
	NetworkRestricted   = "restricted-development"
	NetworkUnrestricted = "unrestricted-legacy"
)

// NormalizeNetwork maps an agent network profile to a local profile.
func NormalizeNetwork(profile string) string {
	if profile == "" {
		return NetworkOffline
	}
	return profile
}

// UsesNetNamespace reports whether the profile requires a private network
// namespace.
func UsesNetNamespace(profile string) bool {
	switch NormalizeNetwork(profile) {
	case NetworkOffline, NetworkBrokerOnly, NetworkRestricted:
		return true
	}
	return false
}

// setupNetwork applies the profile inside the process's network namespace.
// It must run before confinement and before the harness starts.
func setupNetwork(profile string) error {
	switch NormalizeNetwork(profile) {
	case NetworkOffline, NetworkBrokerOnly:
		// Only loopback exists in a fresh netns. External routes are absent.
		return setLoopbackUp()
	case NetworkUnrestricted, "":
		return nil
	case NetworkRestricted:
		return errors.New("network profile restricted-development is not implemented for the local backend (fail closed)")
	default:
		return fmt.Errorf("unknown local network profile %q", profile)
	}
}

// setLoopbackUp brings the loopback interface up via ioctl.
func setLoopbackUp() error {
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("socket for loopback ioctl: %w", err)
	}
	defer unix.Close(fd)
	req, err := unix.NewIfreq("lo")
	if err != nil {
		return err
	}
	if err := unix.IoctlIfreq(fd, unix.SIOCGIFFLAGS, req); err != nil {
		return fmt.Errorf("get lo flags: %w", err)
	}
	req.SetUint16(req.Uint16() | unix.IFF_UP)
	if err := unix.IoctlIfreq(fd, unix.SIOCSIFFLAGS, req); err != nil {
		return fmt.Errorf("set lo up: %w", err)
	}
	return nil
}
