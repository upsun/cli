//go:build !windows

package authchannel

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/upsun/cli/internal/config"
)

// dirPrefix is the prefix of the name of an auth channel's directory, which is followed by the ID of the process
// that listens on its socket.
const dirPrefix = "cli-auth-"

// staleDirAge is the minimum age of an auth channel's directory that may be removed by another process, so that
// one is not removed before its socket is created.
const staleDirAge = time.Minute

// listen listens on a Unix socket in a new temporary directory, which only the current user can access. Its
// path is passed to cmd in <PREFIX>WRAPPER_AUTH_SOCKET.
//
// The directory is removed when the listener is closed. Directories that are left over, if this process is ended by a
// signal, are removed by a later one, while the legacy CLI runs.
func listen(cnf *config.Config, cmd *exec.Cmd, debugLog func(string, ...any)) (net.Listener, error) {
	parents := socketParents(cnf)
	var errs []error
	for _, parent := range parents {
		if err := checkParent(parent); err != nil {
			errs = append(errs, err)
			continue
		}
		dir, err := os.MkdirTemp(parent, dirPrefix+strconv.Itoa(os.Getpid())+"-")
		if err != nil {
			errs = append(errs, err)
			continue
		}
		path := filepath.Join(dir, "s")
		l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
		if err != nil {
			_ = os.RemoveAll(dir)
			errs = append(errs, err)
			continue
		}
		cmd.Env = append(cmd.Env, cnf.Application.EnvPrefix+"WRAPPER_AUTH_SOCKET="+path)
		swept := make(chan struct{})
		go func() {
			defer close(swept)
			for _, p := range parents {
				removeStaleDirs(p, debugLog)
			}
		}()
		return &unixListener{UnixListener: l, dir: dir, swept: swept}, nil
	}
	return nil, errors.Join(errs...)
}

// socketParents returns the directories in which to try to create the socket's directory: the CLI's temporary
// directory if it is set in <PREFIX>TMP, the system's temporary directory, the CLI's default temporary directory
// (which the legacy CLI needs anyway), then /tmp.
//
// Directories on network filesystems are moved to the end, as a socket on NFS may stop accepting connections shortly
// after it is created.
func socketParents(cnf *config.Config) []string {
	var dirs []string
	add := func(dir string) {
		// A socket's path is limited to 104 bytes on macOS, and 108 on Linux.
		if dir != "" && len(dir) <= 64 && !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	cliTemp, err := cnf.TempDir()
	if err != nil {
		cliTemp = ""
	}
	if os.Getenv(cnf.Application.EnvPrefix+"TMP") != "" {
		add(cliTemp)
	}
	add(os.TempDir())
	add(cliTemp)
	add("/tmp")
	return localFirst(dirs, isNetworkFS)
}

// localFirst moves the directories for which isNetwork returns true to the end, keeping the order otherwise.
func localFirst(dirs []string, isNetwork func(string) bool) []string {
	var local, network []string
	for _, d := range dirs {
		if isNetwork(d) {
			network = append(network, d)
		} else {
			local = append(local, d)
		}
	}
	return append(local, network...)
}

// checkParent checks that others cannot replace the socket's directory in parent: it must not be world-writable,
// unless it has the sticky bit (e.g. /tmp).
func checkParent(parent string) error {
	info, err := os.Stat(parent)
	if err != nil {
		return err
	}
	if info.Mode().Perm()&0o002 != 0 && info.Mode()&os.ModeSticky == 0 {
		return fmt.Errorf("world-writable directory without the sticky bit: %s", parent)
	}
	return nil
}

type unixListener struct {
	*net.UnixListener
	dir   string
	swept chan struct{} // Closed when stale directories have been removed.
}

// Close stops listening and removes the socket's directory, once stale directories have been removed.
func (l *unixListener) Close() error {
	err := errors.Join(l.UnixListener.Close(), os.RemoveAll(l.dir))
	<-l.swept
	return err
}

// removeStaleDirs removes the current user's auth channel directories in parent that are no longer used: their
// process does not exist, and nothing listens on their socket. The socket is checked too, as the process may be in
// another PID namespace (e.g. in a container that shares the directory).
func removeStaleDirs(parent string, debugLog func(string, ...any)) {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return
	}
	for _, e := range entries {
		pid, ok := dirPID(e.Name())
		// IsDir does not follow symbolic links.
		if !ok || !e.IsDir() || processExists(pid) {
			continue
		}
		dir := filepath.Join(parent, e.Name())
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || time.Since(info.ModTime()) < staleDirAge {
			continue
		}
		if st, ok := info.Sys().(*syscall.Stat_t); !ok || int(st.Uid) != os.Getuid() {
			continue
		}
		if socketInUse(filepath.Join(dir, "s")) {
			continue
		}
		debugLog("Removing a stale auth channel directory: %s", dir)
		_ = os.RemoveAll(dir)
	}
}

// dirPID returns the process ID in the name of an auth channel directory.
func dirPID(name string) (int, bool) {
	rest, ok := strings.CutPrefix(name, dirPrefix)
	if !ok {
		return 0, false
	}
	s, _, ok := strings.Cut(rest, "-")
	if !ok {
		return 0, false
	}
	pid, err := strconv.Atoi(s)
	return pid, err == nil && pid > 0
}

// processExists reports whether a process exists, including one owned by another user.
func processExists(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// socketInUse reports whether a Unix socket may be in use: it is only known not to be if it does not exist, or if
// connecting to it is refused.
func socketInUse(path string) bool {
	conn, err := net.DialTimeout("unix", path, time.Second)
	if err == nil {
		_ = conn.Close()
		return true
	}
	return !errors.Is(err, syscall.ECONNREFUSED) && !errors.Is(err, syscall.ENOENT)
}

// peerPID returns the ID of the process at the other end of a Unix socket connection.
func peerPID(conn net.Conn) (int, error) {
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return 0, fmt.Errorf("unexpected connection type: %T", conn)
	}
	rc, err := uc.SyscallConn()
	if err != nil {
		return 0, err
	}
	var pid int
	var pidErr error
	if err := rc.Control(func(fd uintptr) { pid, pidErr = socketPeerPID(int(fd)) }); err != nil {
		return 0, err
	}
	return pid, pidErr
}
