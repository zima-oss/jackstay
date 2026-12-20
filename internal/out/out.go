// Package out is `jst out -- COMMAND` and `jst out last` (output shortening, experimental;
// docs/guide/guard.md): the command runs, its whole output is kept in the project's outputs folder,
// and at most the project's output limit of it is printed, its head and its tail, with a line that
// says what was cut and how to read it. The guard's hook runs a command so in `guard.output` mode
// rewrite.
package out

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/zima-oss/jackstay/internal/cli"
	"github.com/zima-oss/jackstay/internal/config"
	"github.com/zima-oss/jackstay/internal/receipts"
	"github.com/zima-oss/jackstay/internal/supervise"
	"github.com/zima-oss/jackstay/internal/telemetry"
)

func init() {
	cli.Register(cli.Command{Name: "out", Summary: "run a command, print at most the output limit of what it prints, keep it whole",
		Usage: help, Run: command})
	cli.Register(cli.Command{Name: "out last", Summary: "what jst out kept last: the whole output, or some of its lines",
		Usage: lastHelp, Run: last})
}

// Exit statuses of jst out's own (the command's own status otherwise).
const (
	statusRequest     = 2
	statusCannotStart = 127
)

// keep is how many outputs jst out keeps for a project, the newest.
const keep = 30

// folderOf is the folder jst out keeps outputs in for the project at the working folder, and the
// project's output limit in bytes.
func folderOf() (string, int, error) {
	working, err := os.Getwd()
	if err != nil {
		return "", 0, err
	}
	root, loaded, err := config.Load(working, []string{"guard"})
	if err != nil {
		root, _ = config.Find(working)
		loaded = config.Config{}
	}
	_, limit := config.OutputShortening(loaded.Section("guard"))
	if limit == 0 {
		limit = config.DefaultOutputLimitKB * 1024
	}
	outputs, err := receipts.OutputsFolder(config.ProjectName(root, loaded, working))
	if err != nil {
		return "", 0, err
	}
	return filepath.Join(outputs, "out"), limit, nil
}

func command(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	if len(args) < 2 || args[0] != "--" {
		fmt.Fprintln(stderr, usage)
		return statusRequest
	}
	folder, limit, err := folderOf()
	if err != nil {
		fmt.Fprintln(stderr, "jst out:", err)
		return statusRequest
	}
	kept, err := keepFile(folder, time.Now())
	if err != nil {
		fmt.Fprintf(stderr, "jst out: the output cannot be kept (%v), so it is printed whole\n", err)
		return run(args[1:], stdout, stderr, stderr)
	}
	writer := &lockedWriter{file: kept}
	status := run(args[1:], writer, writer, stderr)
	if err := kept.Close(); err != nil {
		fmt.Fprintf(stderr, "jst out: the kept output may not be whole: %v\n", err)
	}
	lines, cut, err := printShort(kept.Name(), limit, stdout)
	if err != nil {
		fmt.Fprintf(stderr, "jst out: %v\n", err)
	}
	telemetry.Note(telemetry.EventOutRun, attribute.Int(telemetry.AttrOutLines, lines), attribute.Int(telemetry.AttrOutCut, cut))
	return status
}

// run runs the command in its own group, its output to the writers, and gives its status as a
// shell gives it.
func run(argv []string, toStdout, toStderr, stderr io.Writer) int {
	signals := supervise.Listen(context.Background(), supervise.RealClock())
	defer signals.Close()
	outcome, err := supervise.Run(signals, supervise.Spec{Argv: argv, Mode: supervise.Group, Stdin: os.Stdin,
		StdoutTo: toStdout, StderrTo: toStderr, Say: stderr, Who: "jst out"})
	var startErr *supervise.StartError
	if errors.As(err, &startErr) {
		fmt.Fprintf(stderr, "jst out: %v\n", startErr)
		return statusCannotStart
	}
	for _, problem := range outcome.Problems {
		fmt.Fprintf(stderr, "jst out: %v\n", problem)
	}
	if outcome.StoppedBy != 0 {
		signals.Close()
		return supervise.EndBy(outcome.StoppedBy)
	}
	return outcome.Status()
}

// lockedWriter is the kept file both streams write to, each from its own goroutine.
type lockedWriter struct {
	mutex sync.Mutex
	file  *os.File
}

func (locked *lockedWriter) Write(data []byte) (int, error) {
	locked.mutex.Lock()
	defer locked.mutex.Unlock()
	return locked.file.Write(data)
}

// keepFile makes the file a run's output is kept in, and removes the oldest beyond keep.
func keepFile(folder string, now time.Time) (*os.File, error) {
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(folder, receipts.RunID(now, os.Getpid())+".log"), // #nosec G304 -- jackstay's own folder
		os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	names := keptNames(folder)
	for _, name := range names[:max(0, len(names)-keep)] {
		_ = os.Remove(filepath.Join(folder, name))
	}
	return file, nil
}

// keptNames are the kept outputs in folder, oldest first (a run id begins with its start time).
func keptNames(folder string) []string {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil
	}
	var names []string
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".log") && entry.Type().IsRegular() {
			names = append(names, entry.Name())
		}
	}
	slices.Sort(names)
	return names
}

// readLines are the lines of a kept output.
func readLines(place string) ([]string, error) {
	file, err := os.Open(place) // #nosec G304 -- jackstay's own folder
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	var lines []string
	reader := bufio.NewReader(file)
	for {
		text, err := reader.ReadString('\n')
		if text != "" {
			lines = append(lines, strings.TrimSuffix(text, "\n"))
		}
		if errors.Is(err, io.EOF) {
			return lines, nil
		}
		if err != nil {
			return lines, err
		}
	}
}

// printShort prints the kept output whole when it is within limit bytes; else as many of its first
// lines and of its last as fit half the limit each, and between them the line that says what was
// cut. It gives the number of lines and of those cut.
func printShort(place string, limit int, stdout io.Writer) (int, int, error) {
	lines, err := readLines(place)
	size := 0
	for _, text := range lines {
		size += len(text) + 1
	}
	if size <= limit {
		for _, text := range lines {
			fmt.Fprintln(stdout, text)
		}
		return len(lines), 0, err
	}
	head, used := 0, 0
	for head < len(lines) && used+len(lines[head])+1 <= limit/2 {
		used += len(lines[head]) + 1
		head++
	}
	tail, used := len(lines), 0
	for tail > head && used+len(lines[tail-1])+1 <= limit/2 {
		used += len(lines[tail-1]) + 1
		tail--
	}
	for _, text := range lines[:head] {
		fmt.Fprintln(stdout, text)
	}
	cut := tail - head
	fmt.Fprintf(stdout, "jst out: %d lines cut (%d to %d of %d); jst out last [--lines A-B]\n", cut, head+1, tail, len(lines))
	for _, text := range lines[tail:] {
		fmt.Fprintln(stdout, text)
	}
	return len(lines), cut, err
}

// last is `jst out last [--lines A-B]`.
func last(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	first, final := 1, 0
	switch {
	case len(args) == 0:
	case len(args) == 2 && args[0] == "--lines":
		var ok bool
		if first, final, ok = lineRange(args[1]); !ok {
			fmt.Fprintln(stderr, lastUsage)
			return statusRequest
		}
	default:
		fmt.Fprintln(stderr, lastUsage)
		return statusRequest
	}
	folder, _, err := folderOf()
	if err != nil {
		fmt.Fprintln(stderr, "jst out last:", err)
		return statusRequest
	}
	names := keptNames(folder)
	if len(names) == 0 {
		fmt.Fprintln(stderr, "jst out last: jst out has kept no output for this project")
		return 1
	}
	lines, err := readLines(filepath.Join(folder, names[len(names)-1]))
	if err != nil {
		fmt.Fprintln(stderr, "jst out last:", err)
		return 1
	}
	if final == 0 || final > len(lines) {
		final = len(lines)
	}
	printed := 0
	for index := first; index <= final; index++ {
		fmt.Fprintln(stdout, lines[index-1])
		printed++
	}
	telemetry.Note(telemetry.EventOutReread, attribute.Int(telemetry.AttrOutLines, printed))
	return 0
}

// lineRange reads A-B: 1 <= A <= B.
func lineRange(text string) (int, int, bool) {
	start, end, ok := strings.Cut(text, "-")
	first, errFirst := strconv.Atoi(start)
	final, errFinal := strconv.Atoi(end)
	if !ok || errFirst != nil || errFinal != nil || first < 1 || final < first {
		return 0, 0, false
	}
	return first, final, true
}
