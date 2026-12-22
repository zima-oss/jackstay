package testrepo

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// UseGitItself puts git's own folder of programs (`git --exec-path`, which holds git) first on PATH,
// for the TestMain of a package that starts git thousands of times. On a Mac the `git` on PATH is
// usually Apple's stub, which looks up the real program at each start and takes about three times as
// long as git itself: with the race detector such a package comes near go test's ten minutes. Where
// git does not say, PATH stays as it is.
func UseGitItself() {
	out, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		return
	}
	folder := strings.TrimSpace(string(out))
	if _, err := os.Stat(filepath.Join(folder, "git")); err == nil {
		_ = os.Setenv("PATH", folder+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
}
