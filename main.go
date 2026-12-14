package main

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/muesli/reflow/dedent"
	"github.com/muesli/reflow/indent"
	"github.com/muesli/reflow/wordwrap"
	"golang.org/x/term"
	"monks.co/run/printer"
	"monks.co/run/runner"
	"monks.co/run/session"
	"monks.co/run/task"
	"monks.co/run/taskfile"
	"monks.co/run/tui"
)

// --- Invocation types ---

type RunInvocation struct {
	Task string   `pos:"0" required:"true"`
	Dir  string   `flag:"dir" alias:"C" default:"." usage:"Look for a root taskfile in the given directory."`
	Skip []string `flag:"skip" usage:"Skip a task, replacing it with a no-op stub. Can be passed more than once."`
	UI   string   `flag:"ui" usage:"Select the UI ('tui' or 'printer'). Defaults to 'tui' for long tasks when stdout is a TTY, and 'printer' otherwise (for short tasks or non-TTY stdout)."`
}

type InspectInvocation struct {
	Task string `pos:"0"`
	Dir  string `flag:"dir" alias:"C" default:"." usage:"Look for a root taskfile in the given directory."`
	List bool   `flag:"list" required:"true" usage:"Display the task list and exit. If run is invoked with both -list and a task ID, that task's dependencies are displayed."`
}

type SessionInvocation struct {
	Dir     string `flag:"dir" alias:"C" default:"." usage:"Look for a root taskfile in the given directory."`
	Name    string `flag:"session" required:"true" usage:"The name of the task you started (e.g. dev)."`
	Status  bool   `flag:"status" usage:"Show whether each task is running, failed, or done."`
	Restart string `flag:"restart" usage:"Restart a task. Useful after changing code."`
	Log     string `flag:"log" usage:"Write a task's output to a log file. The file path is printed to stdout and is based on the task name (e.g. ~/.local/share/run/.../logs/build.log). Read it with cat, tail -f, or any other tool."`
	Nolog   string `flag:"nolog" usage:"Stop writing a task's output to its log file."`
}

type InfoInvocation struct {
	Version      bool `flag:"version" usage:"Display the version and exit."`
	Help         bool `flag:"help" usage:"Display the help text and exit."`
	License      bool `flag:"license" usage:"Display the license info and exit."`
	Credits      bool `flag:"credits" usage:"Display the open source credits and exit."`
	Contributors bool `flag:"contributors" usage:"Display the contributors list and exit."`
}

// --- Mode definitions ---

func newModes(runInv *RunInvocation, inspectInv *InspectInvocation, sessionInv *SessionInvocation, infoInv *InfoInvocation) []mode {
	return []mode{
		{
			name:        "RUNNING TASKS",
			description: "Execute a task and its dependencies.",
			usage:       "run [flags] <task>",
			inv:         runInv,
		},
		{
			name:        "INTERACTING WITH RUNNING TASKS",
			description: "In addition to the TUI, you can check on and control long-running tasks from the command line. Use -session with the name of the task you started (e.g. if you ran `run dev`, use -session=dev).",
			examples: []string{
				"run -session=<name> -status",
				"run -session=<name> -restart=<task>",
				"run -session=<name> -log=<task>",
				"run -session=<name> -nolog=<task>",
			},
			inv: sessionInv,
		},
		{
			name:        "INSPECTING THE TASKFILE",
			description: "Display information about the taskfile.",
			examples: []string{
				"run -list",
				"run -list <task>",
			},
			inv: inspectInv,
		},
		{
			name: "ABOUT",
			inv:  infoInv,
			after: func() string {
				return versionInline() + "\n" + licenseInline()
			},
		},
	}
}

func main() {
	stdoutIsTTY := term.IsTerminal(int(os.Stdout.Fd()))
	os.Exit(runCLI(os.Args[1:], os.Stdin, os.Stdout, os.Stderr, stdoutIsTTY))
}

func runCLI(args []string, stdin io.Reader, stdout, stderr io.Writer, stdoutIsTTY bool) int {
	var (
		runInv     RunInvocation
		inspectInv InspectInvocation
		sessionInv SessionInvocation
		infoInv    InfoInvocation
	)
	modes := newModes(&runInv, &inspectInv, &sessionInv, &infoInv)
	styles := newCLIStyles(stdoutIsTTY)

	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	registerFlags(fs, modes)

	posArgs, flagCounts, err := parseInterspersed(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(stdout, renderHelp(fs, modes, styles))
			return 0
		}
		writeUsageError(stderr, err.Error())
		return 2
	}
	syncSharedFlags(fs, modes)
	setFlags := visitedFlags(fs)

	if infoInv.Help {
		fmt.Fprintln(stdout, renderHelp(fs, modes, styles))
		return 0
	}

	if len(posArgs) > 1 {
		writeUsageError(stderr, fmt.Sprintf("expected at most one task argument, got %d (%s)", len(posArgs), strings.Join(posArgs, ", ")))
		return 2
	}
	var posArg string
	if len(posArgs) == 1 {
		posArg = posArgs[0]
	}

	if len(setFlags) == 0 && posArg == "" {
		fmt.Fprintln(stdout, renderHelp(fs, modes, styles))
		return 0
	}

	if !validUI(runInv.UI) {
		writeUsageError(stderr, fmt.Sprintf("invalid value %q for flag -ui (expected 'tui' or 'printer')", runInv.UI))
		return 2
	}

	m := resolveMode(modes, setFlags, posArg)
	if m == nil {
		writeUsageError(stderr, diagnoseModeError(modes, setFlags, posArg))
		return 2
	}
	setPositional(m, posArg)

	switch m.inv.(type) {
	case *InfoInvocation:
		return handleInfo(&infoInv, stdout, stderr, styles)
	case *InspectInvocation:
		return handleInspect(&inspectInv, stdout, stderr, styles)
	case *SessionInvocation:
		return handleSession(&sessionInv, setFlags, flagCounts, stdout, stderr, stdoutIsTTY)
	case *RunInvocation:
		return handleRun(&runInv, stdin, stdout, stderr, stdoutIsTTY)
	default:
		return 2
	}
}

func writeUsageError(stderr io.Writer, msg string) {
	fmt.Fprintf(stderr, "run: %s\nrun 'run -help' for usage\n", msg)
}

func validUI(ui string) bool {
	return ui == "" || ui == "tui" || ui == "printer"
}

func handleInfo(inv *InfoInvocation, stdout, stderr io.Writer, styles cliStyles) int {
	var active []string
	if inv.Version {
		active = append(active, "-version")
	}
	if inv.License {
		active = append(active, "-license")
	}
	if inv.Credits {
		active = append(active, "-credits")
	}
	if inv.Contributors {
		active = append(active, "-contributors")
	}
	if len(active) == 0 {
		writeUsageError(stderr, "no info flag enabled")
		return 2
	}
	if len(active) > 1 {
		writeUsageError(stderr, fmt.Sprintf("only one info flag may be specified at a time (got %s)", strings.Join(active, ", ")))
		return 2
	}

	switch {
	case inv.Version:
		fmt.Fprintln(stdout, versionText(styles))
	case inv.License:
		fmt.Fprintln(stdout, licenseText(styles))
	case inv.Credits:
		fmt.Fprint(stdout, creditsText(styles))
	case inv.Contributors:
		fmt.Fprint(stdout, contributorsText(styles))
	}
	return 0
}

func handleInspect(inv *InspectInvocation, stdout, stderr io.Writer, styles cliStyles) int {
	if !inv.List {
		writeUsageError(stderr, "-list must be true")
		return 2
	}
	allTasks, err := taskfile.Load(inv.Dir, inv.Task)
	if err != nil {
		fmt.Fprintf(stderr, "run: error loading tasks:\n%s\n", err)
		return 1
	}
	if inv.Task != "" {
		if !allTasks.Has(inv.Task) {
			writeUnknownTask(stderr, "unknown task", inv.Task, allTasks.IDs())
			return 1
		}
		fmt.Fprintln(stdout, tasklistText(allTasks.Subtree(inv.Task), styles))
	} else {
		fmt.Fprintln(stdout, tasklistText(allTasks, styles))
	}
	return 0
}

func handleSession(inv *SessionInvocation, setFlags map[string]bool, flagCounts map[string]int, stdout, stderr io.Writer, stdoutIsTTY bool) int {
	for _, name := range []string{"session", "restart", "log", "nolog"} {
		if flagCounts[name] > 1 {
			writeUsageError(stderr, fmt.Sprintf("-%s may only be specified once", name))
			return 2
		}
	}
	if inv.Name == "" {
		writeUsageError(stderr, "-session requires a non-empty session name")
		return 2
	}

	var ops []string
	if inv.Status {
		ops = append(ops, "-status")
	}
	if setFlags["log"] {
		ops = append(ops, "-log")
	}
	if setFlags["nolog"] {
		ops = append(ops, "-nolog")
	}
	if setFlags["restart"] {
		ops = append(ops, "-restart")
	}
	if len(ops) == 0 {
		writeUsageError(stderr, "no session operation specified; use one of -status, -log, -nolog, or -restart")
		return 2
	}
	if len(ops) > 1 {
		writeUsageError(stderr, fmt.Sprintf("only one session operation may be specified at a time (got %s)", strings.Join(ops, ", ")))
		return 2
	}
	if setFlags["log"] && inv.Log == "" {
		writeUsageError(stderr, "-log requires a non-empty task ID")
		return 2
	}
	if setFlags["nolog"] && inv.Nolog == "" {
		writeUsageError(stderr, "-nolog requires a non-empty task ID")
		return 2
	}
	if setFlags["restart"] && inv.Restart == "" {
		writeUsageError(stderr, "-restart requires a non-empty task ID")
		return 2
	}

	absDir, err := filepath.Abs(inv.Dir)
	if err != nil {
		fmt.Fprintf(stderr, "run: error resolving directory: %s\n", err)
		return 1
	}

	client, err := session.Connect(inv.Name, absDir)
	if err != nil {
		fmt.Fprintf(stderr, "run: error connecting to session %q: %s\n", inv.Name, err)
		return 1
	}

	switch {
	case inv.Status:
		status, err := client.Status()
		if err != nil {
			fmt.Fprintf(stderr, "run: %s\n", err)
			return 1
		}
		if stdoutIsTTY {
			for _, t := range status.Tasks {
				logIndicator := ""
				if t.Log {
					logIndicator = "  [log]"
				}
				fmt.Fprintf(stdout, "%-40s %s%s\n", t.ID, t.Status, logIndicator)
			}
		} else {
			enc := jsontext.NewEncoder(stdout, jsontext.WithIndent("  "), json.Deterministic(true))
			if err := json.MarshalEncode(enc, status); err != nil {
				fmt.Fprintf(stderr, "run: %s\n", err)
				return 1
			}
		}

	case inv.Log != "":
		path, err := client.EnableLog(inv.Log)
		if err != nil {
			fmt.Fprintf(stderr, "run: %s\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "logging to %s\n", path)

	case inv.Nolog != "":
		if err := client.DisableLog(inv.Nolog); err != nil {
			fmt.Fprintf(stderr, "run: %s\n", err)
			return 1
		}
		fmt.Fprintln(stdout, "file logging disabled")

	case inv.Restart != "":
		if err := client.Restart(inv.Restart); err != nil {
			fmt.Fprintf(stderr, "run: %s\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "restarted %s\n", inv.Restart)
	}
	return 0
}

func handleRun(inv *RunInvocation, stdin io.Reader, stdout, stderr io.Writer, stdoutIsTTY bool) int {
	targets := make([]string, 0, 1+len(inv.Skip))
	targets = append(targets, inv.Task)
	targets = append(targets, inv.Skip...)
	allTasks, err := taskfile.Load(inv.Dir, targets...)
	if err != nil {
		fmt.Fprintf(stderr, "run: error loading tasks:\n%s\n", err)
		return 1
	}

	if len(inv.Skip) > 0 {
		for _, id := range inv.Skip {
			if !allTasks.Has(id) {
				writeUnknownTask(stderr, "cannot skip unknown task", id, allTasks.IDs())
				return 1
			}
		}
		skipSet := map[string]struct{}{}
		for _, id := range inv.Skip {
			skipSet[id] = struct{}{}
		}
		var tasks []task.Task
		for _, id := range allTasks.IDs() {
			t := allTasks.Get(id)
			if _, ok := skipSet[id]; ok {
				t = task.SkipTask(t)
			}
			tasks = append(tasks, t)
		}
		allTasks = task.NewLibrary(tasks...)
	}

	taskID := inv.Task
	if !allTasks.Has(taskID) {
		writeUnknownTask(stderr, "unknown task", taskID, allTasks.IDs())
		return 1
	}

	useTUI := false
	switch inv.UI {
	case "tui":
		useTUI = true
	case "printer":
		useTUI = false
	case "":
		if stdoutIsTTY {
			if allTasks.Get(taskID).Metadata().Type == "long" {
				useTUI = true
			}
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(),
		syscall.SIGHUP, syscall.SIGTERM, syscall.SIGINT, syscall.SIGQUIT)
	defer stop()

	var runErr error
	if useTUI {
		runErr = tui.Start(ctx, stdin, stdout, inv.Dir, allTasks, taskID)
	} else {
		subtree := allTasks.Subtree(taskID)
		prn := printer.New(subtree.LongestID(), stdout, stdoutIsTTY)
		r, err := runner.New(runner.RunTypeShort, inv.Dir, allTasks, taskID, prn, runner.WithInteractive(stdoutIsTTY))
		if err != nil {
			fmt.Fprintf(stderr, "run: %s\n", err)
			return 1
		}
		runErr = r.Start(ctx)
	}

	if runErr != nil && errors.Is(runErr, context.Canceled) {
		fmt.Fprintln(stderr, "Canceled")
		return 0
	} else if runErr != nil {
		fmt.Fprintf(stderr, "run: %s\n", runErr)
		return 1
	}
	return 0
}

// --- Help text helpers ---

func tasklistText(tasks task.Library, styles cliStyles) string {
	b := &strings.Builder{}
	fmt.Fprintln(b, styles.header("TASKS"))
	for i, id := range tasks.IDs() {
		if i != 0 {
			b.WriteString("\n")
		}
		t := tasks.Get(id)
		meta := t.Metadata()

		fmt.Fprintf(b, "  %s\n", styles.taskID(id))
		fmt.Fprintf(b, "    Type: %s\n", styles.italic(meta.Type))
		if meta.Description != "" {
			fmt.Fprintf(b, "    Description:\n")
			desc := strings.TrimRight(dedent.String(meta.Description), "\n")
			b.WriteString(indent.String(styles.italic(desc), 6) + "\n")
		}
		if len(meta.Dependencies) != 0 {
			fmt.Fprintf(b, "    Dependencies:\n")
			for _, dep := range meta.Dependencies {
				fmt.Fprintf(b, "      - %s\n", dep)
			}
		}
		if len(meta.Triggers) != 0 {
			fmt.Fprintf(b, "    Triggers:\n")
			for _, dep := range meta.Triggers {
				fmt.Fprintf(b, "      - %s\n", dep)
			}
		}
		if len(meta.Watch) != 0 {
			fmt.Fprintf(b, "    Watch:\n")
			for _, dep := range meta.Watch {
				fmt.Fprintf(b, "      - %s\n", dep)
			}
		}
	}
	return b.String()
}

func versionText(styles cliStyles) string {
	return styles.header("VERSION") + "\n" + versionInline()
}

func creditsText(styles cliStyles) string {
	b := &strings.Builder{}
	fmt.Fprintln(b, styles.header("CREDITS"))
	fmt.Fprintln(b, indent.String(wordwrap.String(Credits, 78), 2))
	return b.String()
}

func contributorsText(styles cliStyles) string {
	b := &strings.Builder{}
	fmt.Fprintln(b, styles.header("CONTRIBUTORS"))
	fmt.Fprintln(b, indent.String(wordwrap.String(Contributors, 78), 2))
	return b.String()
}

func versionInline() string {
	b := &strings.Builder{}
	fmt.Fprintln(b, "  Version:", Version)
	if Revision != "unknown" {
		if DirtyBuild {
			fmt.Fprintln(b, "  Dirty Build")
			fmt.Fprintln(b, "  Last commit:", ReleaseDate)
		} else {
			fmt.Fprintln(b, "  Revision:", Revision)
			fmt.Fprintln(b, "  Committed:", ReleaseDate)
		}
	}
	return b.String()
}

func licenseInline() string {
	b := &strings.Builder{}
	b.WriteString(indent.String(wordwrap.String(statement, 60), 2) + "\n")
	b.WriteString("\n")
	b.WriteString("  Run `run -license` for more info.\n")
	b.WriteString("\n")
	b.WriteString("  © Andrew Monks <a@monks.co>\n")
	return b.String()
}

var statement = "Run is free for noncommercial and small-business use, with a guarantee that fair, reasonable, and nondiscriminatory paid-license terms will be available for everyone else. Ask about paid licenses at a@monks.co."

func licenseText(styles cliStyles) string {
	b := &strings.Builder{}
	fmt.Fprintln(b, styles.header("LICENSE"))
	b.WriteString("  © Andrew Monks <a@monks.co>\n")
	b.WriteString("\n")
	b.WriteString(indent.String(wordwrap.String(statement, 70), 2) + "\n")
	b.WriteString("\n")
	b.WriteString("\n")
	b.WriteString(indent.String(wordwrap.String(License, 70), 2))
	return b.String()
}
