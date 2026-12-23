package gitcli

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

func TestProgram(t *testing.T) {
	const (
		xcode = "/Applications/Xcode.app/Contents/Developer"
		tools = "/Library/Developer/CommandLineTools"
		other = "/Applications/Other.app"
	)
	installed := []string{xcode + "/usr/bin/git", tools + "/usr/bin/git", other + "/Contents/Developer/usr/bin/git"}
	xcodeLink := map[string]string{"/var/db/xcode_select_link": xcode}
	bothLinks := map[string]string{"/var/select/developer_dir": tools, "/var/db/xcode_select_link": xcode}
	for name, given := range map[string]struct {
		onPath string // "" is Apple's stub
		env    []string
		links  map[string]string
		files  []string // nil is installed
		want   string
	}{
		"the stub, with a link":           {links: xcodeLink, want: xcode + "/usr/bin/git"},
		"the newer link comes first":      {links: bothLinks, want: tools + "/usr/bin/git"},
		"the user's own git":              {onPath: "/opt/homebrew/bin/git", links: xcodeLink, want: "git"},
		"no git on PATH":                  {onPath: "none", links: xcodeLink, want: "git"},
		"DEVELOPER_DIR as a folder":       {env: []string{"DEVELOPER_DIR=" + tools}, links: xcodeLink, want: tools + "/usr/bin/git"},
		"DEVELOPER_DIR as an application": {env: []string{"DEVELOPER_DIR=" + other}, links: xcodeLink, want: other + "/Contents/Developer/usr/bin/git"},
		"the last DEVELOPER_DIR counts":   {env: []string{"DEVELOPER_DIR=" + tools, "DEVELOPER_DIR=" + other}, want: other + "/Contents/Developer/usr/bin/git"},
		"an empty DEVELOPER_DIR is none":  {env: []string{"DEVELOPER_DIR="}, links: xcodeLink, want: xcode + "/usr/bin/git"},
		"a DEVELOPER_DIR with no git":     {env: []string{"DEVELOPER_DIR=/nowhere"}, links: xcodeLink, want: "git"},
		"a relative DEVELOPER_DIR":        {env: []string{"DEVELOPER_DIR=here"}, links: xcodeLink, files: []string{"here/usr/bin/git"}, want: "git"},
		"no link: Xcode":                  {want: xcode + "/usr/bin/git"},
		"no link and no Xcode: the tools": {files: []string{tools + "/usr/bin/git"}, want: tools + "/usr/bin/git"},
		"no link and nothing installed":   {files: []string{}, want: "git"},
		"a link to a folder that is gone": {links: map[string]string{"/var/db/xcode_select_link": "/gone"}, want: "git"},
		"a link that cannot be read":      {links: map[string]string{"/var/db/xcode_select_link": "unreadable"}, want: "git"},
		"a linked folder with no git":     {links: xcodeLink, files: []string{tools + "/usr/bin/git"}, want: "git"},
	} {
		t.Run(name, func(t *testing.T) {
			onPath, files := given.onPath, given.files
			if onPath == "" {
				onPath = appleStub
			}
			if files == nil {
				files = installed
			}
			got := machine{
				lookPath: func(string) (string, error) {
					if onPath == "none" {
						return "", exec.ErrNotFound
					}
					return onPath, nil
				},
				readLink: func(path string) (string, error) {
					switch folder := given.links[path]; folder {
					case "":
						return "", &fs.PathError{Op: "readlink", Path: path, Err: fs.ErrNotExist}
					case "unreadable":
						return "", &fs.PathError{Op: "readlink", Path: path, Err: fs.ErrPermission}
					default:
						return folder, nil
					}
				},
				executable: func(path string) bool { return slices.Contains(files, path) },
			}.program(given.env)
			if got != given.want {
				t.Errorf("got %s, want %s", got, given.want)
			}
		})
	}
}

func TestExecutableFile(t *testing.T) {
	folder := t.TempDir()
	plain, program := filepath.Join(folder, "plain"), filepath.Join(folder, "program")
	if err := errors.Join(os.WriteFile(plain, nil, 0o600), os.WriteFile(program, nil, 0o700)); err != nil { // #nosec G306 -- a program is executable
		t.Fatal(err)
	}
	if executableFile(folder) || executableFile(plain) || executableFile(filepath.Join(folder, "none")) || !executableFile(program) {
		t.Error("only a regular file that can be executed is a program")
	}
}
