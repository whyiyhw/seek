//go:build linux

package sandbox

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Landlock is filesystem-only (AllowNetwork ignored) and applies to the
// calling process; Go has no pre-exec hook, so seek re-execs itself as a
// trampoline.

// trampolineArg is the hidden argv[1] marking a re-exec whose only job is
// to lock itself down and exec the wrapped command. Distinctive on
// purpose so a real user command can never collide with it.
const trampolineArg = "__seek_sandbox_landlock_exec"

// LANDLOCK_RULE_PATH_BENEATH is the only rule type; x/sys/unix exports the
// access-fs constants and syscall numbers but not this enum, so define it.
const rulePathBeneath = 1

func Available() bool { return landlockABI() >= 1 }

// trampolineHost records that this binary's entry point called
// RunTrampolineIfRequested, i.e. it can serve as the re-exec target.
var trampolineHost atomic.Bool

// noHostMsg is printed (prefixed "seek sandbox:", a runner-failure
// marker) when Argv is used in a binary that never installed the hook.
const noHostMsg = "seek sandbox: this binary never called RunTrampolineIfRequested; refusing to run unconfined"

// Fails closed AND fast when the running binary is not a trampoline host (a
// test binary without the TestMain hook, another embedder): re-exec'ing such a
// binary does not jail anything — a `go test` binary ignores the marker and
// re-runs its whole suite, which recurses until the bash timeout.
func Argv(opt Options, name string, args ...string) (string, []string) {
	if !trampolineHost.Load() {
		return "/bin/sh", []string{"-c", "echo '" + noHostMsg + "' >&2; exit 127"}
	}
	out := append([]string{trampolineArg, encodeOptions(opt), "--", name}, args...)
	return self(), out
}

// RunTrampolineIfRequested must be the FIRST thing main() calls. In a
// trampoline re-exec it applies Landlock and exec's the wrapped command — it
// never returns on success, and FAILS CLOSED (exits non-zero) if the jail
// can't be applied, so a command can never escape by the sandbox silently
// no-op'ing.
func RunTrampolineIfRequested() {
	if len(os.Args) < 2 || os.Args[1] != trampolineArg {
		trampolineHost.Store(true)
		return
	}
	// argv: [self, trampolineArg, <b64 opts>, "--", cmd, args…]
	if len(os.Args) < 5 || os.Args[3] != "--" {
		fmt.Fprintln(os.Stderr, "seek sandbox: malformed trampoline argv")
		os.Exit(127)
	}
	opt, err := decodeOptions(os.Args[2])
	if err != nil {
		fmt.Fprintln(os.Stderr, "seek sandbox: "+err.Error())
		os.Exit(127)
	}
	if err := applyLandlock(opt); err != nil {
		fmt.Fprintln(os.Stderr, "seek sandbox: landlock: "+err.Error())
		os.Exit(127) // fail closed — do NOT run unconfined
	}
	argv := os.Args[4:]
	path := argv[0]
	if lp, err := exec.LookPath(path); err == nil {
		path = lp
	}
	err = unix.Exec(path, argv, os.Environ())
	// Exec only returns on failure.
	fmt.Fprintln(os.Stderr, "seek sandbox: exec "+argv[0]+": "+err.Error())
	os.Exit(127)
}

// landlockABI returns the kernel's Landlock ABI version, or -1 if Landlock
// is unavailable (ENOSYS / disabled).
func landlockABI() int {
	r, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, uintptr(unix.LANDLOCK_CREATE_RULESET_VERSION))
	if errno != 0 {
		return -1
	}
	return int(r)
}

// writeMask is the set of write-ish FS access rights to HANDLE (deny by
// default), masked to those the detected ABI understands — handling a
// right an older kernel doesn't know makes create_ruleset return EINVAL.
func writeMask(abi int) uint64 {
	m := uint64(unix.LANDLOCK_ACCESS_FS_WRITE_FILE |
		unix.LANDLOCK_ACCESS_FS_REMOVE_DIR |
		unix.LANDLOCK_ACCESS_FS_REMOVE_FILE |
		unix.LANDLOCK_ACCESS_FS_MAKE_CHAR |
		unix.LANDLOCK_ACCESS_FS_MAKE_DIR |
		unix.LANDLOCK_ACCESS_FS_MAKE_REG |
		unix.LANDLOCK_ACCESS_FS_MAKE_SOCK |
		unix.LANDLOCK_ACCESS_FS_MAKE_FIFO |
		unix.LANDLOCK_ACCESS_FS_MAKE_BLOCK |
		unix.LANDLOCK_ACCESS_FS_MAKE_SYM)
	if abi >= 2 {
		m |= uint64(unix.LANDLOCK_ACCESS_FS_REFER)
	}
	if abi >= 3 {
		m |= uint64(unix.LANDLOCK_ACCESS_FS_TRUNCATE)
	}
	if abi >= 5 {
		m |= uint64(unix.LANDLOCK_ACCESS_FS_IOCTL_DEV)
	}
	return m
}

// writableDevices are the harmless sinks granted write access on top of
// WritableDirs (the darwin profile's `(literal "/dev/null")`).
var writableDevices = []string{"/dev/null", "/dev/zero", "/dev/full"}

// fileRights are the handled rights a rule on a non-directory may carry.
const fileRights = uint64(unix.LANDLOCK_ACCESS_FS_WRITE_FILE |
	unix.LANDLOCK_ACCESS_FS_TRUNCATE |
	unix.LANDLOCK_ACCESS_FS_IOCTL_DEV)

func applyLandlock(opt Options) error {
	abi := landlockABI()
	if abi < 1 {
		return errors.New("landlock unavailable")
	}
	handled := writeMask(abi)

	attr := unix.LandlockRulesetAttr{Handled_access_fs: handled}
	rfd, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET,
		uintptr(unsafe.Pointer(&attr)), unsafe.Sizeof(attr), 0)
	if errno != 0 {
		return fmt.Errorf("create_ruleset: %w", errno)
	}
	defer unix.Close(int(rfd))

	// /dev/null and other write-only sinks must be granted: git opens
	// /dev/null O_RDWR and dies with exit 128 without it.
	paths := append([]string{}, opt.WritableDirs...)
	if tmp := os.TempDir(); tmp != "" {
		paths = append(paths, tmp)
	}
	paths = append(paths, writableDevices...)
	for _, d := range paths {
		if d == "" {
			continue
		}
		fd, err := unix.Open(d, unix.O_PATH|unix.O_CLOEXEC, 0)
		if err != nil {
			continue // a missing allowed path just isn't granted; not fatal
		}
		access := handled
		var st unix.Stat_t
		if unix.Fstat(fd, &st) == nil && st.Mode&unix.S_IFMT != unix.S_IFDIR {
			// A non-directory rule may only carry file rights; any
			// directory right makes add_rule fail with EINVAL.
			access &= fileRights
		}
		pb := unix.LandlockPathBeneathAttr{Allowed_access: access, Parent_fd: int32(fd)}
		_, _, e := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE,
			rfd, rulePathBeneath, uintptr(unsafe.Pointer(&pb)), 0, 0, 0)
		unix.Close(fd)
		if e != 0 {
			return fmt.Errorf("add_rule(%s): %w", d, e)
		}
	}

	// no_new_privs is required before restrict_self (unless CAP_SYS_ADMIN).
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("prctl(no_new_privs): %w", err)
	}
	if _, _, e := unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, rfd, 0, 0); e != 0 {
		return fmt.Errorf("restrict_self: %w", e)
	}
	return nil
}

func self() string {
	if p, err := os.Executable(); err == nil {
		return p
	}
	return "/proc/self/exe"
}

func encodeOptions(o Options) string {
	b, _ := json.Marshal(o)
	return base64.RawStdEncoding.EncodeToString(b)
}

func decodeOptions(s string) (Options, error) {
	b, err := base64.RawStdEncoding.DecodeString(s)
	if err != nil {
		return Options{}, fmt.Errorf("decode opts: %w", err)
	}
	var o Options
	if err := json.Unmarshal(b, &o); err != nil {
		return Options{}, fmt.Errorf("unmarshal opts: %w", err)
	}
	return o, nil
}
