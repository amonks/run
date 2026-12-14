package main

import (
	"bytes"
	"encoding/json/v2"
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"monks.co/run/runner"
	"monks.co/run/session"
	"monks.co/run/task"
)

func execCLI(args []string, stdoutIsTTY bool) (code int, stdout, stderr string) {
	var outBuf, errBuf bytes.Buffer
	code = runCLI(args, strings.NewReader(""), &outBuf, &errBuf, stdoutIsTTY)
	return code, outBuf.String(), errBuf.String()
}

func writeTestTaskfile(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "tasks.toml"), []byte(content), 0644); err != nil {
		t.Fatalf("write tasks.toml: %v", err)
	}
}

const sampleTaskfile = `
[[task]]
  id = "dep"
  type = "short"
  description = "dependency task"
  cmd = "echo dep-ran"

[[task]]
  id = "hello"
  type = "short"
  description = """
    Line one of description
    Line two of description
  """
  dependencies = ["dep"]
  cmd = "echo hello-world"

[[task]]
  id = "fail"
  type = "short"
  cmd = "exit 7"

[[task]]
  id = "brigid-deploy"
  type = "short"
  cmd = "echo deploy"

[[task]]
  id = "brigid-logs"
  type = "short"
  cmd = "echo logs"

[[task]]
  id = "brigid-restart"
  type = "short"
  cmd = "echo restart"

[[task]]
  id = "brigid-status"
  type = "short"
  cmd = "echo status"

[[task]]
  id = "brigid-sync"
  type = "short"
  cmd = "echo sync"

[[task]]
  id = "brigid-tail"
  type = "short"
  cmd = "echo tail"

[[task]]
  id = "build"
  type = "short"
  cmd = "echo build"
`

func TestNonTTYNoANSI(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeTestTaskfile(t, dir, sampleTaskfile)

	cases := []struct {
		name     string
		args     []string
		contains []string
	}{
		{
			name:     "bare run",
			args:     nil,
			contains: []string{"RUNNING TASKS", "INTERACTING WITH RUNNING TASKS", "INSPECTING THE TASKFILE", "ABOUT"},
		},
		{
			name:     "-h",
			args:     []string{"-h"},
			contains: []string{"RUNNING TASKS", "-dir=string, -C=string"},
		},
		{
			name:     "-help",
			args:     []string{"-help"},
			contains: []string{"RUNNING TASKS", "-dir=string, -C=string"},
		},
		{
			name:     "--help",
			args:     []string{"--help"},
			contains: []string{"RUNNING TASKS", "-dir=string, -C=string"},
		},
		{
			name:     "-list",
			args:     []string{"-C", dir, "-list"},
			contains: []string{"TASKS", "hello", "Type: short", "Line one of description", "Dependencies:"},
		},
		{
			name:     "-list with task",
			args:     []string{"-C", dir, "-list", "hello"},
			contains: []string{"TASKS", "hello", "dep"},
		},
		{
			name:     "-version",
			args:     []string{"-version"},
			contains: []string{"VERSION", "Version:"},
		},
		{
			name:     "-credits",
			args:     []string{"-credits"},
			contains: []string{"CREDITS"},
		},
		{
			name:     "-contributors",
			args:     []string{"-contributors"},
			contains: []string{"CONTRIBUTORS"},
		},
		{
			name:     "-license",
			args:     []string{"-license"},
			contains: []string{"LICENSE", "Andrew Monks"},
		},
		{
			name:     "run short task",
			args:     []string{"-C", dir, "hello"},
			contains: []string{"dep-ran", "hello-world"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			code, stdout, stderr := execCLI(tc.args, false)
			if code != 0 {
				t.Fatalf("exit code = %d, want 0 (stderr=%q)", code, stderr)
			}
			if stderr != "" {
				t.Errorf("expected empty stderr, got %q", stderr)
			}
			if strings.Contains(stdout, "\x1b") {
				t.Errorf("non-TTY stdout must not contain ANSI escapes, got:\n%q", stdout)
			}
			for _, want := range tc.contains {
				if !strings.Contains(stdout, want) {
					t.Errorf("stdout missing %q:\n%s", want, stdout)
				}
			}
		})
	}
}

func TestTTYAppliesStyling(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeTestTaskfile(t, dir, sampleTaskfile)

	cases := []struct {
		name string
		args []string
	}{
		{"bare run", nil},
		{"-help", []string{"-help"}},
		{"-list", []string{"-C", dir, "-list"}},
		{"-version", []string{"-version"}},
		{"-credits", []string{"-credits"}},
		{"-contributors", []string{"-contributors"}},
		{"-license", []string{"-license"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			code, stdout, stderr := execCLI(tc.args, true)
			if code != 0 {
				t.Fatalf("exit code = %d, want 0 (stderr=%q)", code, stderr)
			}
			if stderr != "" {
				t.Errorf("expected empty stderr, got %q", stderr)
			}
			if !strings.Contains(stdout, "\x1b[") {
				t.Errorf("TTY stdout should contain ANSI styling, got:\n%q", stdout)
			}
		})
	}
}

func TestHelpAndBareRun(t *testing.T) {
	t.Parallel()

	bareCode, bareOut, bareErr := execCLI(nil, false)
	if bareCode != 0 || bareErr != "" {
		t.Fatalf("bare run: code=%d stderr=%q", bareCode, bareErr)
	}

	for _, flagArg := range []string{"-h", "-help", "--help"} {
		code, out, stderr := execCLI([]string{flagArg}, false)
		if code != 0 {
			t.Errorf("%s: exit code = %d, want 0", flagArg, code)
		}
		if stderr != "" {
			t.Errorf("%s: stderr = %q, want empty", flagArg, stderr)
		}
		if out != bareOut {
			t.Errorf("%s output differed from bare run", flagArg)
		}
	}

	// Verify -C alias rendering in help output (appears in Run, Session, Inspect).
	if got := strings.Count(bareOut, `-dir=string, -C=string (default ".")`); got != 3 {
		t.Errorf("expected -dir=string, -C=string (default \".\") 3 times in help, got %d:\n%s", got, bareOut)
	}

	// Verify -ui help documents automatic selection behavior accurately.
	for _, want := range []string{"'tui'", "'printer'", "long tasks", "TTY"} {
		if !strings.Contains(bareOut, want) {
			t.Errorf("help missing %q in -ui description:\n%s", want, bareOut)
		}
	}
}

func TestUsageErrorsExit2(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeTestTaskfile(t, dir, sampleTaskfile)

	cases := []struct {
		name       string
		args       []string
		wantStderr string
	}{
		{"unknown flag", []string{"-bogus"}, "flag provided but not defined: -bogus"},
		{"unknown double-dash flag", []string{"--nope"}, "flag provided but not defined: -nope"},
		{"bad bool value", []string{"-list=notabool"}, "invalid boolean value"},
		{"missing dir value", []string{"-dir"}, "flag needs an argument: -dir"},
		{"missing C value", []string{"-C"}, "flag needs an argument: -C"},
		{"extra positional args", []string{"a", "b"}, "expected at most one task argument"},
		{"extra positional args with list", []string{"-list", "a", "b"}, "expected at most one task argument"},
		{"mixed list and ui", []string{"-list", "-ui=printer"}, "incompatible flags"},
		{"mixed list and skip", []string{"-list", "-skip=dep"}, "incompatible flags"},
		{"mixed session and list", []string{"-session=dev", "-list"}, "incompatible flags"},
		{"mixed version and list", []string{"-version", "-list"}, "incompatible flags"},
		{"mixed version and dir", []string{"-version", "-dir=."}, "incompatible flags"},
		{"session with positional", []string{"-session=dev", "foo"}, "unexpected argument"},
		{"session status with positional", []string{"-session=dev", "-status", "foo"}, "unexpected argument"},
		{"version with positional", []string{"-version", "foo"}, "unexpected argument"},
		{"dir with no task or mode", []string{"-dir=."}, "missing task or mode flag"},
		{"C with no task or mode", []string{"-C", dir}, "missing task or mode flag"},
		{"ui without task", []string{"-ui=printer"}, "missing required <task> argument"},
		{"skip without task", []string{"-skip=dep"}, "missing required <task> argument"},
		{"status without session", []string{"-status"}, "-session is required"},
		{"list false", []string{"-list=false"}, "-list must be true"},
		{"version false", []string{"-version=false"}, "no info flag enabled"},
		{"help false", []string{"-help=false"}, "no info flag enabled"},
		{"session zero ops", []string{"-session=s"}, "no session operation specified"},
		{"session status false zero ops", []string{"-session=s", "-status=false"}, "no session operation specified"},
		{"session multiple ops status+restart", []string{"-session=s", "-status", "-restart=foo"}, "only one session operation"},
		{"session multiple ops log+nolog", []string{"-session=s", "-log=a", "-nolog=b"}, "only one session operation"},
		{"session repeated restart", []string{"-session=s", "-restart=a", "-restart=b"}, "-restart may only be specified once"},
		{"session repeated log", []string{"-session=s", "-log=a", "-log=b"}, "-log may only be specified once"},
		{"session repeated nolog", []string{"-session=s", "-nolog=a", "-nolog=b"}, "-nolog may only be specified once"},
		{"session repeated session with status", []string{"-session=a", "-session=b", "-status"}, "-session may only be specified once"},
		{"session repeated session", []string{"-session=a", "-session=b"}, "-session may only be specified once"},
		{"session empty name", []string{"-session=", "-status"}, "-session requires a non-empty session name"},
		{"session empty log", []string{"-session=s", "-log="}, "-log requires a non-empty task ID"},
		{"session empty nolog", []string{"-session=s", "-nolog="}, "-nolog requires a non-empty task ID"},
		{"session empty restart", []string{"-session=s", "-restart="}, "-restart requires a non-empty task ID"},
		{"multiple info flags version+license", []string{"-version", "-license"}, "only one info flag"},
		{"multiple info flags credits+contributors", []string{"-credits", "-contributors"}, "only one info flag"},
		{"invalid ui without task", []string{"-ui=bogus"}, `invalid value "bogus" for flag -ui`},
		{"invalid ui with task", []string{"-C", dir, "-ui=bogus", "hello"}, `invalid value "bogus" for flag -ui`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			code, stdout, stderr := execCLI(tc.args, false)
			if code != 2 {
				t.Errorf("exit code = %d, want 2 (stdout=%q, stderr=%q)", code, stdout, stderr)
			}
			if stdout != "" {
				t.Errorf("expected empty stdout on usage error, got %q", stdout)
			}
			if !strings.Contains(stderr, tc.wantStderr) {
				t.Errorf("stderr = %q, want substring %q", stderr, tc.wantStderr)
			}
			if !strings.Contains(stderr, "run 'run -help' for usage") {
				t.Errorf("stderr missing usage hint: %q", stderr)
			}
			if strings.Contains(stderr, "RUNNING TASKS") {
				t.Errorf("stderr should not dump full help text: %q", stderr)
			}
		})
	}
}

func TestSuggestTasks(t *testing.T) {
	t.Parallel()

	ids := []string{
		"test-all",
		"test/unit",
		"apps/foo/test",
		"apps/air/build",
		"apps/air/test",
		"contest",
		"build",
		"brigid-tail",
		"brigid-deploy",
		"brigid-logs",
		"brigid-restart",
		"brigid-status",
		"brigid-sync",
		"brigid-up",
		"build", // duplicate to verify deduplication
	}

	t.Run("exact basename ranked before prefix and substring", func(t *testing.T) {
		got, extra := suggestTasks("test", ids)
		want := []string{"apps/air/test", "apps/foo/test", "test-all", "test/unit", "contest"}
		if strings.Join(got, ",") != strings.Join(want, ",") || extra != 0 {
			t.Errorf("suggestTasks(\"test\") = (%v, %d), want (%v, 0)", got, extra, want)
		}
	})

	t.Run("prefix capped at 5 sorted alphabetically with extra count", func(t *testing.T) {
		got, extra := suggestTasks("brigid", ids)
		want := []string{"brigid-deploy", "brigid-logs", "brigid-restart", "brigid-status", "brigid-sync"}
		if strings.Join(got, ",") != strings.Join(want, ",") || extra != 2 {
			t.Errorf("suggestTasks(\"brigid\") = (%v, %d), want (%v, 2)", got, extra, want)
		}
	})

	t.Run("levenshtein on full ID and final segment", func(t *testing.T) {
		got, extra := suggestTasks("buld", ids)
		want := []string{"build", "apps/air/build"}
		if strings.Join(got, ",") != strings.Join(want, ",") || extra != 0 {
			t.Errorf("suggestTasks(\"buld\") = (%v, %d), want (%v, 0)", got, extra, want)
		}

		gotPath, _ := suggestTasks("apps/air/tst", ids)
		if len(gotPath) == 0 || gotPath[0] != "apps/air/test" {
			t.Errorf("suggestTasks(\"apps/air/tst\") = %v, want first element apps/air/test", gotPath)
		}
	})

	t.Run("case-insensitive exact and path segment", func(t *testing.T) {
		got, _ := suggestTasks("BUILD", ids)
		if len(got) < 2 || got[0] != "build" || got[1] != "apps/air/build" {
			t.Errorf("suggestTasks(\"BUILD\") = %v, want [build apps/air/build ...]", got)
		}

		gotSeg, extra := suggestTasks("air", ids)
		wantSeg := []string{"apps/air/build", "apps/air/test"}
		if strings.Join(gotSeg, ",") != strings.Join(wantSeg, ",") || extra != 0 {
			t.Errorf("suggestTasks(\"air\") = (%v, %d), want (%v, 0)", gotSeg, extra, wantSeg)
		}
	})

	t.Run("substring match", func(t *testing.T) {
		got, extra := suggestTasks("ontes", ids)
		want := []string{"contest"}
		if strings.Join(got, ",") != strings.Join(want, ",") || extra != 0 {
			t.Errorf("suggestTasks(\"ontes\") = (%v, %d), want (%v, 0)", got, extra, want)
		}

		// Verbatim substring ranks ahead of distance-2 basename edits.
		gotRanked, _ := suggestTasks("ntes", ids)
		if len(gotRanked) == 0 || gotRanked[0] != "contest" {
			t.Errorf("suggestTasks(\"ntes\") = %v, want first element contest", gotRanked)
		}
	})

	t.Run("no matches and empty query", func(t *testing.T) {
		if got, extra := suggestTasks("", ids); len(got) != 0 || extra != 0 {
			t.Errorf("suggestTasks(\"\") = (%v, %d), want empty", got, extra)
		}
		if got, extra := suggestTasks("zzzzzzzz", ids); len(got) != 0 || extra != 0 {
			t.Errorf("suggestTasks(\"zzzzzzzz\") = (%v, %d), want empty", got, extra)
		}
		if got, extra := suggestTasks("q", ids); len(got) != 0 || extra != 0 {
			t.Errorf("suggestTasks(\"q\") = (%v, %d), want empty", got, extra)
		}
	})
}

func TestTaskNotFoundSuggestions(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeTestTaskfile(t, dir, sampleTaskfile)

	t.Run("run unknown task with prefix suggestions capped at 5", func(t *testing.T) {
		t.Parallel()
		code, stdout, stderr := execCLI([]string{"-C", dir, "brigid"}, false)
		if code != 1 {
			t.Fatalf("exit code = %d, want 1", code)
		}
		if stdout != "" {
			t.Errorf("expected empty stdout, got %q", stdout)
		}
		if !strings.Contains(stderr, `run: unknown task "brigid"`) {
			t.Errorf("stderr missing unknown task error: %q", stderr)
		}
		if !strings.Contains(stderr, "did you mean:\n") {
			t.Errorf("stderr missing suggestions header: %q", stderr)
		}
		// 6 brigid-* tasks exist, but suggestions are capped at 5 (alphabetical: deploy..sync, excluding tail).
		for _, want := range []string{"  brigid-deploy", "  brigid-logs", "  brigid-restart", "  brigid-status", "  brigid-sync"} {
			if !strings.Contains(stderr, want) {
				t.Errorf("stderr missing suggestion %q:\n%s", want, stderr)
			}
		}
		if strings.Contains(stderr, "brigid-tail") {
			t.Errorf("stderr exceeded max 5 suggestions (included brigid-tail):\n%s", stderr)
		}
		if !strings.Contains(stderr, "  ... and 1 more (run 'run -list' to see all tasks)\n") {
			t.Errorf("stderr missing truncation notice:\n%s", stderr)
		}
	})

	t.Run("run unknown task with typo", func(t *testing.T) {
		t.Parallel()
		code, stdout, stderr := execCLI([]string{"-C", dir, "buld"}, false)
		if code != 1 || stdout != "" {
			t.Fatalf("code=%d stdout=%q", code, stdout)
		}
		if !strings.Contains(stderr, "  build\n") {
			t.Errorf("stderr should suggest build:\n%s", stderr)
		}
		if strings.Contains(stderr, "... and") {
			t.Errorf("stderr unexpectedly included truncation notice:\n%s", stderr)
		}
	})

	t.Run("list unknown task", func(t *testing.T) {
		t.Parallel()
		code, stdout, stderr := execCLI([]string{"-C", dir, "-list", "helo"}, false)
		if code != 1 {
			t.Fatalf("exit code = %d, want 1", code)
		}
		if stdout != "" {
			t.Errorf("expected empty stdout, got %q", stdout)
		}
		if !strings.Contains(stderr, `run: unknown task "helo"`) || !strings.Contains(stderr, "  hello\n") {
			t.Errorf("stderr should report unknown task and suggest hello:\n%s", stderr)
		}
	})

	t.Run("skip unknown task", func(t *testing.T) {
		t.Parallel()
		code, stdout, stderr := execCLI([]string{"-C", dir, "-skip=buld", "hello"}, false)
		if code != 1 {
			t.Fatalf("exit code = %d, want 1", code)
		}
		if stdout != "" {
			t.Errorf("expected empty stdout, got %q", stdout)
		}
		if !strings.Contains(stderr, `run: cannot skip unknown task "buld"`) || !strings.Contains(stderr, "  build\n") {
			t.Errorf("stderr should report unknown skip task and suggest build:\n%s", stderr)
		}
	})

	t.Run("unknown task with no close match", func(t *testing.T) {
		t.Parallel()
		code, stdout, stderr := execCLI([]string{"-C", dir, "zzzzzzzz"}, false)
		if code != 1 || stdout != "" {
			t.Fatalf("code=%d stdout=%q", code, stdout)
		}
		if strings.Contains(stderr, "did you mean:") {
			t.Errorf("unexpected suggestions in stderr:\n%s", stderr)
		}
		if !strings.Contains(stderr, "run 'run -list'") {
			t.Errorf("stderr missing list hint:\n%s", stderr)
		}
	})
}

func TestSyncSharedFlagsWithAliasC(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		args    []string
		wantDir string
	}{
		{"default", []string{"-list"}, "."},
		{"-C only", []string{"-C", "/tmp/project", "-list"}, "/tmp/project"},
		{"-dir only", []string{"-dir", "/tmp/other", "-list"}, "/tmp/other"},
		{"-dir then -C (last wins)", []string{"-dir", "/tmp/first", "-C", "/tmp/second", "-list"}, "/tmp/second"},
		{"-C then -dir (last wins)", []string{"-C", "/tmp/first", "-dir", "/tmp/second", "-list"}, "/tmp/second"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var (
				runInv     RunInvocation
				inspectInv InspectInvocation
				sessionInv SessionInvocation
				infoInv    InfoInvocation
			)
			modes := newModes(&runInv, &inspectInv, &sessionInv, &infoInv)
			fs := newTestFlagSet(modes)
			if err := fs.Parse(tc.args); err != nil {
				t.Fatalf("Parse(%v): %v", tc.args, err)
			}
			syncSharedFlags(fs, modes)

			if runInv.Dir != tc.wantDir {
				t.Errorf("runInv.Dir = %q, want %q", runInv.Dir, tc.wantDir)
			}
			if inspectInv.Dir != tc.wantDir {
				t.Errorf("inspectInv.Dir = %q, want %q", inspectInv.Dir, tc.wantDir)
			}
			if sessionInv.Dir != tc.wantDir {
				t.Errorf("sessionInv.Dir = %q, want %q", sessionInv.Dir, tc.wantDir)
			}
		})
	}
}

func TestDirAliasCAcrossModes(t *testing.T) {
	dir := t.TempDir()
	writeTestTaskfile(t, dir, sampleTaskfile)

	// Inspect mode: -C matches -dir byte-for-byte.
	codeDir, outDir, errDir := execCLI([]string{"-dir", dir, "-list"}, false)
	codeC, outC, errC := execCLI([]string{"-C", dir, "-list"}, false)
	if codeDir != 0 || codeC != 0 || errDir != "" || errC != "" {
		t.Fatalf("list: dir=(%d,%q) C=(%d,%q)", codeDir, errDir, codeC, errC)
	}
	if outC != outDir {
		t.Errorf("-C -list output != -dir -list output")
	}

	// Run mode: -C runs the task and -skip works.
	code, stdout, stderr := execCLI([]string{"-C", dir, "-skip=dep", "hello"}, false)
	if code != 0 || stderr != "" {
		t.Fatalf("run -C -skip: code=%d stderr=%q", code, stderr)
	}
	if !strings.Contains(stdout, "hello-world") {
		t.Errorf("expected hello-world in stdout:\n%s", stdout)
	}
	if strings.Contains(stdout, "dep-ran") {
		t.Errorf("skipped dep should not have run:\n%s", stdout)
	}

	// Session mode: spin up a real session in a short /tmp path (macOS Unix
	// socket paths have a ~104 byte limit) and connect to it using -C.
	shortHome, err := os.MkdirTemp("/tmp", "rh-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(shortHome) })
	t.Setenv("HOME", shortHome)

	shortDir, err := os.MkdirTemp("/tmp", "rd-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(shortDir) })

	lib := task.NewLibrary(
		task.FuncTask(nil, task.TaskMetadata{ID: "dev", Type: "long"}),
	)
	r, err := runner.New(runner.RunTypeLong, shortDir, lib, "dev", noopMultiWriter{})
	if err != nil {
		t.Fatal(err)
	}
	sess, err := session.New("dev", shortDir, r, func(msg tea.Msg) {
		switch m := msg.(type) {
		case session.QueryFileLogMsg:
			m.Reply <- false
		}
	})
	if err != nil {
		t.Fatalf("session.New: %v", err)
	}
	t.Cleanup(func() { sess.Close() })

	// Non-TTY session status returns JSON.
	code, stdout, stderr = execCLI([]string{"-C", shortDir, "-session=dev", "-status"}, false)
	if code != 0 || stderr != "" {
		t.Fatalf("session -C non-TTY: code=%d stderr=%q", code, stderr)
	}
	var sr session.StatusResponse
	if err := json.Unmarshal([]byte(stdout), &sr); err != nil {
		t.Fatalf("expected JSON status output, got %q: %v", stdout, err)
	}
	if sr.Session != "dev" || len(sr.Tasks) != 1 || sr.Tasks[0].ID != "dev" {
		t.Errorf("unexpected status response: %+v", sr)
	}

	// TTY session status returns table output.
	code, stdout, stderr = execCLI([]string{"-C", shortDir, "-session=dev", "-status"}, true)
	if code != 0 || stderr != "" {
		t.Fatalf("session -C TTY: code=%d stderr=%q", code, stderr)
	}
	if !strings.Contains(stdout, "dev") || !strings.Contains(stdout, "not_started") {
		t.Errorf("unexpected TTY status output: %q", stdout)
	}
}

func TestRuntimeErrorsGoToStderr(t *testing.T) {
	t.Parallel()

	emptyDir := t.TempDir()
	taskDir := t.TempDir()
	writeTestTaskfile(t, taskDir, sampleTaskfile)

	t.Run("missing taskfile on list", func(t *testing.T) {
		t.Parallel()
		code, stdout, stderr := execCLI([]string{"-C", emptyDir, "-list"}, false)
		if code != 1 {
			t.Errorf("exit code = %d, want 1", code)
		}
		if stdout != "" {
			t.Errorf("expected empty stdout, got %q", stdout)
		}
		if !strings.Contains(stderr, "run: error loading tasks:") {
			t.Errorf("unexpected stderr: %q", stderr)
		}
	})

	t.Run("missing taskfile on run", func(t *testing.T) {
		t.Parallel()
		code, stdout, stderr := execCLI([]string{"-C", emptyDir, "hello"}, false)
		if code != 1 {
			t.Errorf("exit code = %d, want 1", code)
		}
		if stdout != "" {
			t.Errorf("expected empty stdout, got %q", stdout)
		}
		if !strings.Contains(stderr, "run: error loading tasks:") {
			t.Errorf("unexpected stderr: %q", stderr)
		}
	})

	t.Run("failing task reports error on stderr", func(t *testing.T) {
		t.Parallel()
		code, _, stderr := execCLI([]string{"-C", taskDir, "fail"}, false)
		if code != 1 {
			t.Errorf("exit code = %d, want 1", code)
		}
		if !strings.Contains(stderr, "run:") {
			t.Errorf("expected error on stderr, got %q", stderr)
		}
	})

	t.Run("unreachable session reports error on stderr", func(t *testing.T) {
		t.Parallel()
		code, stdout, stderr := execCLI([]string{"-C", emptyDir, "-session=nonexistent", "-status"}, false)
		if code != 1 {
			t.Errorf("exit code = %d, want 1", code)
		}
		if stdout != "" {
			t.Errorf("expected empty stdout, got %q", stdout)
		}
		if !strings.Contains(stderr, `run: error connecting to session "nonexistent"`) {
			t.Errorf("unexpected stderr: %q", stderr)
		}
	})
}

func TestInterspersedFlags(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeTestTaskfile(t, dir, sampleTaskfile)

	t.Run("run with trailing -ui and -C", func(t *testing.T) {
		t.Parallel()
		code, stdout, stderr := execCLI([]string{"hello", "-ui=printer", "-C", dir}, false)
		if code != 0 || stderr != "" {
			t.Fatalf("code=%d stderr=%q", code, stderr)
		}
		if !strings.Contains(stdout, "dep-ran") || !strings.Contains(stdout, "hello-world") {
			t.Errorf("stdout = %q, want dep-ran and hello-world", stdout)
		}
	})

	t.Run("run with trailing -skip= and -skip", func(t *testing.T) {
		t.Parallel()
		for _, args := range [][]string{
			{"hello", "-C", dir, "-skip=dep"},
			{"hello", "-skip", "dep", "-C", dir},
		} {
			code, stdout, stderr := execCLI(args, false)
			if code != 0 || stderr != "" {
				t.Fatalf("args %v: code=%d stderr=%q", args, code, stderr)
			}
			if !strings.Contains(stdout, "hello-world") || strings.Contains(stdout, "dep-ran") {
				t.Errorf("args %v: stdout = %q, want hello-world without dep-ran", args, stdout)
			}
		}
	})

	t.Run("list with trailing -C or trailing -list", func(t *testing.T) {
		t.Parallel()
		_, wantOut, _ := execCLI([]string{"-C", dir, "-list", "hello"}, false)
		for _, args := range [][]string{
			{"-list", "hello", "-C", dir},
			{"hello", "-list", "-C", dir},
		} {
			code, stdout, stderr := execCLI(args, false)
			if code != 0 || stderr != "" {
				t.Fatalf("args %v: code=%d stderr=%q", args, code, stderr)
			}
			if stdout != wantOut {
				t.Errorf("args %v: stdout differed from leading-flag form", args)
			}
		}
	})

	t.Run("double-dash preserves dash-prefixed task name", func(t *testing.T) {
		t.Parallel()
		code, stdout, stderr := execCLI([]string{"-C", dir, "--", "-weird-task"}, false)
		if code != 1 {
			t.Fatalf("exit code = %d, want 1 (stderr=%q)", code, stderr)
		}
		if stdout != "" {
			t.Errorf("expected empty stdout, got %q", stdout)
		}
		if !strings.Contains(stderr, `run: unknown task "-weird-task"`) {
			t.Errorf("stderr = %q, want unknown task -weird-task", stderr)
		}
	})

	t.Run("trailing help flag prints help", func(t *testing.T) {
		t.Parallel()
		for _, flagArg := range []string{"-h", "-help", "--help"} {
			code, stdout, stderr := execCLI([]string{"hello", flagArg}, false)
			if code != 0 || stderr != "" {
				t.Fatalf("hello %s: code=%d stderr=%q", flagArg, code, stderr)
			}
			if !strings.Contains(stdout, "RUNNING TASKS") {
				t.Errorf("hello %s: missing help text:\n%s", flagArg, stdout)
			}
		}
	})

	t.Run("trailing unknown flag or missing value or extra positionals exit 2", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name       string
			args       []string
			wantStderr string
		}{
			{"trailing unknown flag", []string{"hello", "-bogus"}, "flag provided but not defined: -bogus"},
			{"trailing missing value", []string{"hello", "-C"}, "flag needs an argument: -C"},
			{"extra positional before flags", []string{"a", "b", "-C", dir}, "expected at most one task argument"},
			{"extra positional after double-dash", []string{"hello", "-C", dir, "--", "-other"}, "expected at most one task argument"},
		}
		for _, tc := range cases {
			code, stdout, stderr := execCLI(tc.args, false)
			if code != 2 {
				t.Errorf("%s: exit code = %d, want 2 (stderr=%q)", tc.name, code, stderr)
			}
			if stdout != "" {
				t.Errorf("%s: expected empty stdout, got %q", tc.name, stdout)
			}
			if !strings.Contains(stderr, tc.wantStderr) {
				t.Errorf("%s: stderr = %q, want %q", tc.name, stderr, tc.wantStderr)
			}
		}
	})
}

func newTestFlagSet(modes []mode) *flag.FlagSet {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	registerFlags(fs, modes)
	return fs
}

type noopMultiWriter struct{}

func (noopMultiWriter) Writer(string) io.Writer { return io.Discard }
