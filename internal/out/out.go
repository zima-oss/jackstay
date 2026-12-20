// Package out is `jst out -- COMMAND`, `jst out show ID` and `jst out last` (output shortening,
// experimental; docs/guide/guard.md): the command runs, its whole output is kept in the project's
// outputs folder, and at most the project's output limit of it is printed, its head and its tail,
// with a line that names the run and the lines cut. The guard's hook runs a command so in
// `guard.output` mode rewrite.
//
// A capture is written as ID.part while its command runs. Read to its end, it is published as
// ID.log by a rename; one that was not (its output not read to the end, a write that failed) becomes
// ID.partial. A .part file left behind is a run still going or one that was killed. Only a .log is
// ever printed as an output.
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

// keep is how many outputs jst out keeps for a project, the newest.
const keep = 30

// The suffixes of a capture: complete, being written (or killed), and ended without being whole.
const (
	suffixComplete = ".log"
	suffixRunning  = ".part"
	suffixPartial  = ".partial"
)

// runIDPattern is a run id as receipts.RunID makes it.
var runIDPattern = regexp.MustCompile(`^[0-9a-f]+-[0-9]+$`)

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
	id := receipts.RunID(time.Now(), os.Getpid())
	kept, err := keepFile(folder, id)
	if err != nil {
		fmt.Fprintf(stderr, "jst out: the output cannot be kept (%v), so it is printed whole\n", err)
		status, _ := run(args[1:], stdout, stderr, stderr)
		return status
	}
	writer := &lockedWriter{file: kept}
	status, unread := run(args[1:], writer, writer, stderr)
	problem := unread
	if err := kept.Close(); err != nil && problem == "" {
		problem = err.Error()
	}
	if writer.err != nil && problem == "" {
		problem = writer.err.Error()
	}
	place, err := publish(folder, id, problem == "")
	if err != nil {
		fmt.Fprintf(stderr, "jst out: %v\n", err)
	}
	if problem != "" {
		fmt.Fprintf(stderr, "jst out: the kept output is not whole (%s): run %s is kept as incomplete\n", problem, id)
	}
	lines, cut, err := printShort(place, id, limit, stdout)
	if err != nil {
		fmt.Fprintf(stderr, "jst out: %v\n", err)
	}
	telemetry.Note(telemetry.EventOutRun, attribute.Int(telemetry.AttrOutLines, lines), attribute.Int(telemetry.AttrOutCut, cut))
	return status
}

// run runs the command in its own group, its output to the writers, and gives its status as a
// shell gives it and why its output was not read to the end ("" when it was). A run jackstay was
// asked to stop ends this process by that signal; its capture stays unfinished.
func run(argv []string, toStdout, toStderr, stderr io.Writer) (int, string) {
	signals := supervise.Listen(context.Background(), supervise.RealClock())
	defer signals.Close()
	outcome, err := supervise.Run(signals, supervise.Spec{Argv: argv, Mode: supervise.Group, Stdin: os.Stdin,
		StdoutTo: toStdout, StderrTo: toStderr, Say: stderr, Who: "jst out"})
	var startErr *supervise.StartError
	if errors.As(err, &startErr) {
		fmt.Fprintf(stderr, "jst out: %v\n", startErr)
		return statusCannotStart, ""
	}
	for _, problem := range outcome.Problems {
		fmt.Fprintf(stderr, "jst out: %v\n", problem)
	}
	if outcome.StoppedBy != 0 {
		signals.Close()
		return supervise.EndBy(outcome.StoppedBy), "stopped"
	}
	return outcome.Status(), outcome.Unread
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

// keepFile makes the file a run's output is written to while it runs, and removes the oldest
// captures beyond keep.
func keepFile(folder, id string) (*os.File, error) {
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(folder, id+suffixRunning), // #nosec G304 -- jackstay's own folder
		os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	names := keptNames(folder, suffixComplete, suffixRunning, suffixPartial)
	for _, name := range names[:max(0, len(names)-keep)] {
		_ = os.Remove(filepath.Join(folder, name))
	}
	return file, nil
}

// publish renames a finished run's capture: to ID.log when it is whole, else to ID.partial. It
// gives the capture's path.
func publish(folder, id string, whole bool) (string, error) {
	from := filepath.Join(folder, id+suffixRunning)
	suffix := suffixComplete
	if !whole {
		suffix = suffixPartial
	}
	published := filepath.Join(folder, id+suffix)
	if err := os.Rename(from, published); err != nil {
		return from, err
	}
	return published, nil
}

// keptNames are the captures in folder with one of the suffixes, oldest first (a run id begins
// with its start time).
func keptNames(folder string, suffixes ...string) []string {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil
	}
	var names []string
	for _, entry := range entries {
		if entry.Type().IsRegular() && slices.ContainsFunc(suffixes, func(suffix string) bool {
			return strings.HasSuffix(entry.Name(), suffix)
		}) {
			names = append(names, entry.Name())
		}
	}
	slices.Sort(names)
	return names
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
	for line <= final {
		piece, err := reader.ReadSlice('\n')
		if len(piece) > 0 && line >= first {
			if _, writeErr := stdout.Write(piece); writeErr != nil {
				return printed, writeErr
			}
		}
		ended := len(piece) > 0 && piece[len(piece)-1] == '\n'
		if ended || (errors.Is(err, io.EOF) && len(piece) > 0) {
			if line >= first {
				printed++
			}
			line++
		}
		switch {
		case errors.Is(err, bufio.ErrBufferFull):
		case errors.Is(err, io.EOF):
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
	folder, _, err := folderOf()
	if err != nil {
		fmt.Fprintln(stderr, "jst out show:", err)
		return statusRequest
	}
	id := args[0]
	place := filepath.Join(folder, id+suffixComplete)
	if _, err := os.Stat(place); err != nil {
		switch {
		case fileThere(filepath.Join(folder, id+suffixRunning)):
			fmt.Fprintf(stderr, "jst out show: run %s has not finished: it is still running, or it was stopped\n", id)
		case fileThere(filepath.Join(folder, id+suffixPartial)):
			fmt.Fprintf(stderr, "jst out show: run %s ended without its whole output kept: it is not shown as an output\n", id)
		default:
			fmt.Fprintf(stderr, "jst out show: no output of run %s is kept for this project\n", id)
		}
		return 1
	}
	return reread("show", place, args[1:], stdout, stderr)
}

// last is `jst out last [--lines A-B]`: the newest complete capture.
func last(args []string, _ io.Reader, stdout, stderr io.Writer) int {
	if _, _, ok := rangeArgs(args); !ok {
		fmt.Fprintln(stderr, lastUsage)
		return statusRequest
	}
	folder, _, err := folderOf()
	if err != nil {
		fmt.Fprintln(stderr, "jst out last:", err)
		return statusRequest
	}
	names := keptNames(folder, suffixComplete)
	if len(names) == 0 {
		fmt.Fprintln(stderr, "jst out last: jst out has kept no complete output for this project")
		return 1
	}
	newest := names[len(names)-1]
	fmt.Fprintf(stderr, "jst out last: run %s\n", strings.TrimSuffix(newest, suffixComplete))
	return reread("last", filepath.Join(folder, newest), args, stdout, stderr)
}

// rangeArgs reads nothing or `--lines A-B`.
func rangeArgs(args []string) (int, int, bool) {
	switch {
	case len(args) == 0:
		return 1, math.MaxInt, true
	case len(args) == 2 && args[0] == "--lines":
		return lineRange(args[1])
	}
	return 0, 0, false
}

func fileThere(place string) bool { _, err := os.Stat(place); return err == nil }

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
