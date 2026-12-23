package gitcli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// appleStub is the git macOS ships: xcrun under another name, which looks the real program up at
// every start and takes several times as long as git itself.
const appleStub = "/usr/bin/git"

// developerLinks name the active developer folder, in the order Apple's stub reads them;
// `xcode-select --switch` writes one.
var developerLinks = []string{"/var/select/developer_dir", "/var/db/xcode_select_link"}

// defaultDeveloperFolders are where the stub looks when no link is there, in its order.
var defaultDeveloperFolders = []string{"/Applications/Xcode.app/Contents/Developer", "/Library/Developer/CommandLineTools"}

// machine is what the choice of the program asks of the system; tests state it.
type machine struct {
	lookPath   func(name string) (string, error)
	readLink   func(path string) (string, error)
	executable func(path string) bool
}

var thisMachine = machine{lookPath: exec.LookPath, readLink: os.Readlink, executable: executableFile}

func executableFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

// gitProgram is the git to run with env: "git", or where `git` on PATH is Apple's stub, the git the
// stub would start. It asks a few file questions and starts nothing, so it is asked each time: PATH
// and DEVELOPER_DIR are then always the present ones. Whatever is not as expected leaves "git", and
// the stub decides.
func gitProgram(env []string) string { return thisMachine.program(env) }

func (host machine) program(env []string) string {
	if found, err := host.lookPath("git"); err != nil || found != appleStub {
		return "git"
	}
	for _, folder := range host.developerFolders(env) {
		if git := filepath.Join(folder, "usr/bin/git"); filepath.IsAbs(folder) && host.executable(git) {
			return git
		}
	}
	return "git"
}

// developerFolders are the folders that may be the active developer folder: DEVELOPER_DIR of env
// alone when set (it may name an Xcode.app), else what the first link there is names, else the
// default ones.
func (host machine) developerFolders(env []string) []string {
	stated := ""
	for _, pair := range env {
		if value, found := strings.CutPrefix(pair, "DEVELOPER_DIR="); found {
			stated = value // the last one counts, as in exec.Cmd.Env
		}
	}
	if stated != "" {
		return []string{filepath.Join(stated, "Contents/Developer"), stated}
	}
	for _, link := range developerLinks {
		folder, err := host.readLink(link)
		if err == nil {
			return []string{folder}
		}
		if !os.IsNotExist(err) {
			return nil
		}
	}
	return defaultDeveloperFolders
}
