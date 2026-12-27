package childenv

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// PATH can name a folder of the project: direnv, node_modules/.bin, a bin
// folder. A program there is a project file, which the model can edit and a
// cloned repository can bring along. What the model can start without a question
// must neither be such a program nor find one: go looks up toolchains, compilers
// and git by name, git looks up its filters.

// InProject reports whether PATH leads to a program that lies in the project
// around dir, itself or through a link.
func InProject(program, dir string) bool {
	path, err := exec.LookPath(program)
	if err != nil {
		return errors.Is(err, exec.ErrDot) // PATH holds a relative folder
	}
	p := projectAround(dir)
	return p.holds(filepath.Dir(path)) || p.holds(filepath.Dir(resolve(path)))
}

// OutsidePath returns env with a PATH that leaves out the folders in the
// project around dir, and relative ones.
func OutsidePath(env []string, dir string) []string {
	p, sep := projectAround(dir), string(os.PathListSeparator)
	var keep []string
	for _, d := range filepath.SplitList(os.Getenv("PATH")) {
		// Windows can quote a folder with a ";" in its name; unquoted it would
		// come out as two.
		if filepath.IsAbs(d) && !strings.Contains(d, sep) && !p.holds(d) {
			keep = append(keep, d)
		}
	}
	if keep == nil {
		keep = []string{os.DevNull} // a shell reads "" as the current folder
	}
	return append(env, "PATH="+strings.Join(keep, sep)) // the last entry wins
}

// Git is exec.CommandContext for the git calls that nobody is asked about. It
// runs in dir, or in the current folder when dir is empty. The home folder and
// the top of a disk are no projects: Scoop and per-user installs keep git there,
// and a model working there can edit ~/.gitconfig, so refusing would not help.
func Git(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = cmd.Environ() // never nil: callers append to it
	if noProject(top(dir)) {
		return cmd
	}
	cmd.Env = OutsidePath(cmd.Env, dir)
	if InProject("git", dir) {
		cmd.Err = errors.New("PATH leads to a git inside the project, which seek does not run without asking")
	}
	return cmd
}

// project holds the top folders of a project. Empty means they could not be
// read, and then everything counts as inside.
type project []os.FileInfo

// projectAround finds the project dir belongs to, plus the one seek runs in:
// a sub-agent's dir can be a worktree somewhere else.
func projectAround(dir string) project {
	fi, err := os.Stat(top(dir))
	if err != nil {
		return nil
	}
	p := project{fi}
	if wd := top(""); !noProject(wd) { // cron starts there
		if fi, err := os.Stat(wd); err == nil {
			p = append(p, fi)
		}
	}
	return p
}

func noProject(dir string) bool { return dir == homeDir() || dir == filepath.Dir(dir) }

// top is the outermost folder around dir that a repository or a Go module
// starts in, or dir itself. The home folder is none, though it often holds a
// repository of dotfiles.
func top(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return dir
	}
	abs = resolve(abs)
	if _, err := os.Stat(abs); err != nil {
		return abs
	}
	best, home := abs, homeDir()
	for d := abs; d != home && d != filepath.Dir(d); d = filepath.Dir(d) {
		for _, mark := range []string{".git", ".hg", "go.mod", "go.work"} {
			if _, err := os.Lstat(filepath.Join(d, mark)); err == nil {
				best = d
			}
		}
	}
	return best
}

func (p project) holds(dir string) bool {
	for d := resolve(dir); ; d = filepath.Dir(d) {
		if fi, err := os.Stat(d); err == nil {
			for _, root := range p {
				if os.SameFile(fi, root) {
					return true
				}
			}
		}
		if d == filepath.Dir(d) {
			return len(p) == 0
		}
	}
}

// resolve follows links. That fails on Windows when a folder on the way is a
// junction, which is how Scoop and CI runners install Go; the path as given
// then has to do.
func resolve(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return path
}

func homeDir() string {
	home, _ := os.UserHomeDir()
	return resolve(home)
}
