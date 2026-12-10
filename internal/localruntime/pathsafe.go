package localruntime

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// OpenBeneath opens rel strictly below root using openat2 with
// RESOLVE_BENEATH|RESOLVE_NO_MAGICLINKS. It rejects absolute paths, `..`
// traversal and symlinks that escape the root.
func OpenBeneath(root, rel string) (*os.File, error) {
	if root == "" || !filepath.IsAbs(root) {
		return nil, fmt.Errorf("root must be absolute: %q", root)
	}
	rel = strings.TrimPrefix(filepath.Clean(rel), "/")
	if rel == "" || rel == "." || strings.HasPrefix(rel, "..") {
		return nil, fmt.Errorf("invalid relative path %q", rel)
	}
	dirfd, err := unix.Open(root, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open root %q: %w", root, err)
	}
	defer unix.Close(dirfd)
	fd, err := unix.Openat2(dirfd, rel, &unix.OpenHow{
		Flags:   unix.O_RDONLY | unix.O_CLOEXEC,
		Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_MAGICLINKS,
	})
	if err != nil {
		return nil, fmt.Errorf("open %q beneath %q: %w", rel, root, err)
	}
	return os.NewFile(uintptr(fd), rel), nil
}

// ExistsBeneath reports whether rel exists strictly below root without
// following escaping symlinks.
func ExistsBeneath(root, rel string) bool {
	f, err := OpenBeneath(root, rel)
	if err != nil {
		return false
	}
	_ = f.Close()
	return true
}
