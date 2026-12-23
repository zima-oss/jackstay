// Package out is `jst out -- COMMAND`, `jst out show ID` and `jst out last` (output shortening,
// experimental; docs/guide/guard.md): the command runs, its whole output is kept in the project's
// outputs folder, and at most the project's output limit of it is printed, its head and its tail,
// with a line that names the run and the lines cut. The guard's hook runs a command so in
// `guard.output` mode rewrite.
//
// The captures are kept in a store on the rules of jst test's kept outputs (store.go). Only a
// capture whose end is recorded complete is printed, and only it is reread.
package out

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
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
	cli.Register(cli.Command{Name: "out show", Summary: "an output jst out kept, by its run id: whole, or some of its lines",
		Usage: showHelp, Run: show})
	cli.Register(cli.Command{Name: "out last", Summary: "the newest output jst out kept: whole, or some of its lines",
		Usage: lastHelp, Run: last})
}

// Exit statuses of jst out's own (the command's own status otherwise).
const (
	statusRequest     = 2
	statusCannotStart = 127
)

// runIDPattern is a run id as receipts.RunID makes it.
var runIDPattern = regexp.MustCompile(`^[0-9a-f]+-[0-9]+$`)

// storeOf is the store of the project at the working folder, and the project's output limit in
// bytes.
func storeOf() (store, int, error) {
	working, err := os.Getwd()
	if err != nil {
		return store{}, 0, err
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
	outputs, err := receipts.OutputsFolder(config.StateProject(root, loaded, working))
	if err != nil {
		return store{}, 0, err
	}
	return store{folder: filepath.Join(outputs, "out")}, limit, nil
}

func command(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	if len(args) < 2 || args[0] != "--" {
		fmt.Fprintln(stderr, usage)
		return statusRequest
	}
	kept, limit, err := storeOf()
	if err != nil {
		fmt.Fprintln(stderr, "jst out:", err)
		return statusRequest
	}
	id, file, err := kept.start(time.Now())
	if err != nil {
		fmt.Fprintf(stderr, "jst out: the output cannot be kept (%v), so it is printed whole\n", err)
		status, _, _ := run(args[1:], stdout, stderr, stderr)
		return status
	}
	writer := &lockedWriter{file: file}
	status, problem, started := run(args[1:], writer, writer, stderr)
	if !started {
		// Nothing ran: no output is kept, and the outputs kept before are as they were.
		_ = file.Close()
		_ = os.Remove(kept.path(id, logSuffix))
		return status
	}
	if err := file.Close(); err != nil && problem == "" {
		problem = err.Error()
	}
	if writer.err != nil && problem == "" {
		problem = writer.err.Error()
	}
	conclude(kept, id, problem, limit, stdout, stderr)
	return status
}

// conclude records a finished run's end and prints its capture shortened, when it is whole. One
// that is not whole (problem says why), or whose end cannot be recorded, is not printed, cut or
// offered for a reread: only a warning says so.
func conclude(kept store, id, problem string, limit int, stdout, stderr io.Writer) {
	if err := kept.finish(id, problem, time.Now()); err != nil && problem == "" {
		problem = "its end could not be recorded: " + err.Error()
	}
	if problem != "" {
		fmt.Fprintf(stderr, "jst out: the output of run %s is not whole (%s), so none of it is printed\n", id, problem)
		telemetry.Note(telemetry.EventOutRun, attribute.String(telemetry.AttrReason, problem))
		return
	}
	lines, cut, err := printShort(kept.path(id, logSuffix), id, limit, stdout)
	if err != nil {
		fmt.Fprintf(stderr, "jst out: %v\n", err)
	}
	telemetry.Note(telemetry.EventOutRun, attribute.Int(telemetry.AttrOutLines, lines), attribute.Int(telemetry.AttrOutCut, cut))
}

// run runs the command in its own group, its output to the writers, and gives its status as a
// shell gives it, why its output was not read to the end ("" when it was) and whether it started. A
// run jackstay was asked to stop ends this process by that signal; its capture stays unfinished.
func run(argv []string, toStdout, toStderr, stderr io.Writer) (int, string, bool) {
	signals := supervise.Listen(context.Background(), supervise.RealClock())
	defer signals.Close()
	outcome, err := supervise.Run(signals, supervise.Spec{Argv: argv, Mode: supervise.Group, Stdin: os.Stdin,
		StdoutTo: toStdout, StderrTo: toStderr, Say: stderr, Who: "jst out"})
	var startErr *supervise.StartError
	if errors.As(err, &startErr) {
		fmt.Fprintf(stderr, "jst out: %v\n", startErr)
		return statusCannotStart, "", false
	}
	for _, problem := range outcome.Problems {
		fmt.Fprintf(stderr, "jst out: %v\n", problem)
	}
	if outcome.StoppedBy != 0 {
		signals.Close()
		return supervise.EndBy(outcome.StoppedBy), "stopped", true
	}
	return outcome.Status(), outcome.Unread, true
}

// lockedWriter is the kept file both streams write to, each from its own goroutine; it keeps its
// first error.
type lockedWriter struct {
	mutex sync.Mutex
	file  *os.File
	err   error
}

func (locked *lockedWriter) Write(data []byte) (int, error) {
	locked.mutex.Lock()
	defer locked.mutex.Unlock()
	written, err := locked.file.Write(data)
	if err != nil && locked.err == nil {
		locked.err = err
	}
	return written, err
}

// summary is what one pass over a capture says: its size and its number of lines (a last line
// without a terminator counts).
func summary(source io.Reader) (int64, int, error) {
	reader := bufio.NewReader(source)
	buffer := make([]byte, 64*1024)
	var size int64
	lines := 0
	var last byte
	for {
		count, err := reader.Read(buffer)
		if read := buffer[:count]; len(read) > 0 {
			size += int64(len(read))
			lines += bytes.Count(read, []byte{'\n'})
			last = read[len(read)-1]
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return size, lines, err
		}
	}
	if size > 0 && last != '\n' {
		lines++
	}
	return size, lines, nil
}

// lineBoundary is the offset just after the last '\n' at or before end (from start), or start
// when there is none: the end of the whole lines that fit.
func lineBoundary(file *os.File, start, end int64) (int64, error) {
	if end <= start {
		return start, nil
	}
	data := make([]byte, end-start)
	if _, err := file.ReadAt(data, start); err != nil && !errors.Is(err, io.EOF) {
		return start, err
	}
	return start + int64(bytes.LastIndexByte(data, '\n')+1), nil
}

// tailStart is the first line start at or after from: the offset after the first '\n' at or after
// from-1, or size when there is none.
func tailStart(file *os.File, from, size int64) (int64, error) {
	if from <= 0 {
		return 0, nil
	}
	data := make([]byte, size-from+1)
	if _, err := file.ReadAt(data, from-1); err != nil && !errors.Is(err, io.EOF) {
		return size, err
	}
	newline := bytes.IndexByte(data, '\n')
	if newline < 0 {
		return size, nil
	}
	return from + int64(newline), nil
}

// linesIn counts the lines of a region (a last line without a terminator counts) by reading it.
func linesIn(file *os.File, start, end int64) (int, error) {
	if end <= start {
		return 0, nil
	}
	_, lines, err := summary(io.NewSectionReader(file, start, end-start))
	return lines, err
}

// printShort prints a capture with its terminators as they are: whole when it is within limit
// bytes; else the whole lines that fit half the limit from its start and from its end, and between
// them the line that names the run and the lines cut. Memory is bounded by the limit. It gives the
// number of lines and of those cut.
func printShort(place, id string, limit int, stdout io.Writer) (int, int, error) {
	file, err := os.Open(place) // #nosec G304 -- jackstay's own folder
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = file.Close() }()
	size, total, err := summary(file)
	if err != nil {
		return total, 0, err
	}
	if size <= int64(limit) {
		_, err := io.Copy(stdout, io.NewSectionReader(file, 0, size))
		return total, 0, err
	}
	half := int64(limit / 2)
	headEnd, err := lineBoundary(file, 0, half)
	if err != nil {
		return total, 0, err
	}
	tailFrom, err := tailStart(file, max(headEnd, size-half), size)
	if err != nil {
		return total, 0, err
	}
	headLines, err := linesIn(file, 0, headEnd)
	if err != nil {
		return total, 0, err
	}
	tailLines, err := linesIn(file, tailFrom, size)
	if err != nil {
		return total, 0, err
	}
	if _, err := io.Copy(stdout, io.NewSectionReader(file, 0, headEnd)); err != nil {
		return total, 0, err
	}
	cut := total - headLines - tailLines
	fmt.Fprintf(stdout, "jst out: %d lines cut (%d to %d of %d); jst out show %s --lines %d-%d\n",
		cut, headLines+1, total-tailLines, total, id, headLines+1, total-tailLines)
	_, err = io.Copy(stdout, io.NewSectionReader(file, tailFrom, size-tailFrom))
	return total, cut, err
}

// printLines streams lines first to final (from 1) of a capture, with their terminators, and stops
// after final; it gives the number printed.
func printLines(place string, first, final int, stdout io.Writer) (int, error) {
	file, err := os.Open(place) // #nosec G304 -- jackstay's own folder
	if err != nil {
		return 0, err
	}
	defer func() { _ = file.Close() }()
	reader := bufio.NewReader(file)
	line, printed := 1, 0
	pending := false // the current line has bytes and no terminator yet
	for line <= final {
		piece, err := reader.ReadSlice('\n')
		if len(piece) > 0 {
			pending = true
			if line >= first {
				if _, writeErr := stdout.Write(piece); writeErr != nil {
					return printed, writeErr
				}
			}
			if piece[len(piece)-1] == '\n' {
				if line >= first {
					printed++
				}
				line++
				pending = false
			}
		}
		switch {
		case errors.Is(err, bufio.ErrBufferFull):
		case errors.Is(err, io.EOF):
			if pending && line >= first {
				printed++ // an unterminated last line, however its bytes came
			}
			return printed, nil
		case err != nil:
			return printed, err
		}
	}
	return printed, nil
}

// reread prints a published capture, whole or the lines args name (checked by the caller), and
// notes it.
func reread(who, place string, args []string, stdout, stderr io.Writer) int {
	first, final, ok := rangeArgs(args)
	if !ok {
		return -1
	}
	printed, err := printLines(place, first, final, stdout)
	if err != nil {
		fmt.Fprintf(stderr, "jst out %s: %v\n", who, err)
		return 1
	}
	telemetry.Note(telemetry.EventOutReread, attribute.Int(telemetry.AttrOutLines, printed))
	return 0
}

// show is `jst out show ID [--lines A-B]`.
func show(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 || !runIDPattern.MatchString(args[0]) {
		fmt.Fprintln(stderr, showUsage)
		return statusRequest
	}
	if _, _, ok := rangeArgs(args[1:]); !ok {
		fmt.Fprintln(stderr, showUsage)
		return statusRequest
	}
	kept, _, err := storeOf()
	if err != nil {
		fmt.Fprintln(stderr, "jst out show:", err)
		return statusRequest
	}
	id := args[0]
	switch state, why := kept.state(id); state {
	case stateComplete:
		return reread("show", kept.path(id, logSuffix), args[1:], stdout, stderr)
	case stateUnfinished:
		fmt.Fprintf(stderr, "jst out show: run %s has not finished: it is still running, or it was stopped\n", id)
	case stateIncomplete:
		fmt.Fprintf(stderr, "jst out show: run %s ended without its whole output kept (%s): it is not shown\n", id, why)
	default:
		fmt.Fprintf(stderr, "jst out show: no output of run %s is kept for this project\n", id)
	}
	return 1
}

// last is `jst out last [--lines A-B]`: the newest complete capture.
func last(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	if _, _, ok := rangeArgs(args); !ok {
		fmt.Fprintln(stderr, lastUsage)
		return statusRequest
	}
	kept, _, err := storeOf()
	if err != nil {
		fmt.Fprintln(stderr, "jst out last:", err)
		return statusRequest
	}
	id := kept.newestComplete()
	if id == "" {
		fmt.Fprintln(stderr, "jst out last: jst out has kept no complete output for this project")
		return 1
	}
	fmt.Fprintf(stderr, "jst out last: run %s\n", id)
	return reread("last", kept.path(id, logSuffix), args, stdout, stderr)
}

// rangeArgs reads nothing or `--lines A-B`.
func rangeArgs(args []string) (int, int, bool) {
	switch {
	case len(args) == 0:
		return 1, math.MaxInt, true
	case len(args) == 2 && args[0] == "--lines":
		return lineRange(args[len(args)-1])
	}
	return 0, 0, false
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
