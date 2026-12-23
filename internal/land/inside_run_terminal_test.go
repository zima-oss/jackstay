//go:build integration && terminal

// The agent sandbox refuses /dev/ptmx, so these run with `just terminal`, not in the gate.

package land

import (
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
)

// Set with the package's variables, before the init that makes this binary a client.
var _ = func() bool { clientModes["terminal"] = confirmAtATerminal; return true }()

// confirmAtATerminal runs `jst land --confirm` on a pseudo-terminal and types the number.
func confirmAtATerminal() (string, error) {
	master, slave, err := openPseudoTerminal()
	if err != nil {
		return "", err
	}
	defer func() { _ = master.Close() }()
	go func() { _, _ = io.Copy(io.Discard, master) }() // the echo: a terminal closes once it is read
	command := exec.Command(os.Getenv(jstVariable), "land", "--confirm")
	command.Stdin = slave
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if _, err := io.WriteString(master, "7\n"); err != nil { // read once the command asks
		return "", err
	}
	output, err := command.CombinedOutput()
	_ = slave.Close()
	return string(output), err
}

func TestAConfirmingMergeAtATerminalUnderJstTestIsRefused(t *testing.T) {
	refusedInAScope(t, builtJst(t), "terminal", "jst land: refused")
}

func TestAConfirmingMergeAtATerminalOutsideARunIsMade(t *testing.T) {
	land := newServedLanding(t, builtJst(t))
	answer, merges := land.asked([]string{clientVariable + "=terminal"}, os.Getenv(binaryVariable))
	if len(merges) != 1 || !strings.Contains(answer, "jst land: landed") {
		t.Fatalf("merges %v, answered:\n%s", merges, answer)
	}
}
