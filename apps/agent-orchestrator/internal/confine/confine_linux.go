package confine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// helperName is the name this executable is started under to confine itself.
const helperName = "confine-helper"

// systemPaths are what a program needs to run, in no secret place. The devices are named one by
// one, as /dev may hold more.
var systemPaths = []string{
	"/bin", "/sbin", "/lib", "/lib64", "/usr", "/etc", "/dev/null", "/dev/zero", "/dev/random", "/dev/urandom",
	// It may be a link to a place outside /etc.
	"/etc/resolv.conf",
}

// Command returns the program as a command. The caller may set everything of it but its path,
// arguments and system attributes. The executable must call Main first.
func Command(ctx context.Context, spec Spec, args ...string) (*exec.Cmd, error) {
	// Root would keep its power over the system's files, which are shown as they are.
	if os.Getuid() == 0 {
		return nil, errors.New("a program is not confined as root: use another user")
	}
	program, err := exec.LookPath(spec.Program)
	if err != nil {
		return nil, err
	}
	if program, err = filepath.Abs(program); err != nil {
		return nil, err
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, self)
	cmd.Args = append([]string{helperName, spec.Dir, strings.Join(spec.Show, "\n"), program}, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags: syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS | syscall.CLONE_NEWPID,
		// Only the caller itself exists there, so nothing is gained by it.
		UidMappings: []syscall.SysProcIDMap{{ContainerID: os.Getuid(), HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: os.Getgid(), HostID: os.Getgid(), Size: 1}},
		// For the mounts of the helper, which gives it up again.
		AmbientCaps: []uintptr{unix.CAP_SYS_ADMIN},
	}
	return cmd, nil
}

// Main turns this process into the program if Command started it, and returns otherwise. An
// executable that uses Command calls it before anything else.
func Main() {
	if os.Args[0] != helperName {
		return
	}
	err := errors.New("wrong arguments")
	if len(os.Args) >= 4 {
		err = become(os.Args[1], strings.Split(os.Args[2], "\n"), os.Args[3], os.Args[3:])
	}
	fmt.Fprintln(os.Stderr, "confine:", err)
	os.Exit(1)
}

// become returns only if it fails.
func become(dir string, show []string, program string, args []string) error {
	// The capability is a thread's own, and the program gets that of the thread that starts it.
	runtime.LockOSThread()
	work, err := os.Getwd()
	if err != nil {
		return err
	}
	if program, err = filepath.EvalSymlinks(program); err != nil {
		return err
	}
	if err := enterRoot(dir, append(append(append([]string{}, systemPaths...), program, dir), show...)); err != nil {
		return err
	}
	if err := os.Chdir(work); err != nil {
		return err
	}
	if err := giveUp(); err != nil {
		return err
	}
	return fmt.Errorf("start %s: %w", program, syscall.Exec(program, args, os.Environ()))
}

// giveUp takes from this thread its capabilities, any way to gain new ones and, once it starts the
// program, the files the caller had open.
func giveUp() error {
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var none [2]unix.CapUserData
	if err := unix.Capset(&header, &none[0]); err != nil {
		return fmt.Errorf("give up the capabilities: %w", err)
	}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("refuse new privileges: %w", err)
	}
	if err := unix.CloseRange(3, math.MaxInt32, unix.CLOSE_RANGE_CLOEXEC); err != nil {
		return fmt.Errorf("close the caller's files: %w", err)
	}
	return nil
}

// enterRoot makes a file system that holds only the paths the root of this process.
func enterRoot(dir string, paths []string) error {
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		return fmt.Errorf("separate the mounts: %w", err)
	}
	root := filepath.Join(dir, "root")
	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	if err := unix.Mount("tmpfs", root, "tmpfs", unix.MS_NOSUID|unix.MS_NODEV, "mode=755"); err != nil {
		return fmt.Errorf("make the root: %w", err)
	}
	for _, path := range paths {
		if err := showIn(root, path); err != nil {
			return fmt.Errorf("show %s: %w", path, err)
		}
	}
	proc := filepath.Join(root, "proc")
	if err := os.Mkdir(proc, 0o755); err != nil {
		return err
	}
	if err := unix.Mount("proc", proc, "proc", unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC, ""); err != nil {
		return fmt.Errorf("mount /proc: %w", err)
	}
	if err := os.Chdir(root); err != nil {
		return err
	}
	// The old root ends up over the new one, from where it is removed.
	if err := unix.PivotRoot(".", "."); err != nil {
		return fmt.Errorf("change the root: %w", err)
	}
	if err := unix.Unmount(".", unix.MNT_DETACH); err != nil {
		return fmt.Errorf("remove the old root: %w", err)
	}
	return os.Chdir("/")
}

// showIn makes path appear under root, if it exists. A link at the top, such as /bin, stays one.
func showIn(root, path string) error {
	if path == "" {
		return nil
	}
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		target, err := filepath.EvalSymlinks(path)
		if err != nil {
			return err
		}
		if filepath.Dir(path) == "/" {
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(link, filepath.Join(root, path))
		}
		return showIn(root, target)
	}
	place := filepath.Join(root, path)
	if _, err := os.Lstat(place); err == nil && !info.IsDir() {
		// It came with its directory.
		return nil
	}
	if info.IsDir() {
		err = os.MkdirAll(place, 0o755)
	} else if err = os.MkdirAll(filepath.Dir(place), 0o755); err == nil {
		err = os.WriteFile(place, nil, 0o600)
	}
	if err != nil {
		return err
	}
	return unix.Mount(path, place, "", unix.MS_BIND|unix.MS_REC, "")
}
