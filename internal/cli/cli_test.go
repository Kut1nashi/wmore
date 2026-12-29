package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestHelperProcess is invoked as a subprocess by unit tests to provide
// cross-platform, deterministic child process behavior.
func TestHelperProcess(t *testing.T) {
	if os.Getenv("WMORE_TEST_HELPER") != "1" {
		return
	}
	args := os.Args
	idx := -1
	for i, a := range args {
		if a == "--" {
			idx = i
			break
		}
	}
	if idx < 0 || idx+1 >= len(args) {
		os.Exit(99)
	}
	mode := args[idx+1]
	rest := args[idx+2:]

	switch mode {
	case "echo-exit":
		// echo-exit <code> <stdout> <stderr>
		code, _ := strconv.Atoi(rest[0])
		if len(rest) > 1 && rest[1] != "" {
			fmt.Fprint(os.Stdout, rest[1])
		}
		if len(rest) > 2 && rest[2] != "" {
			fmt.Fprint(os.Stderr, rest[2])
		}
		os.Exit(code)
	case "cat":
		_, _ = io.Copy(os.Stdout, os.Stdin)
		os.Exit(0)
	case "write-file":
		// write-file <path> <content>
		_ = os.WriteFile(rest[0], []byte(rest[1]), 0o644)
		os.Exit(0)
	case "flaky":
		// flaky <counterFile> <succeedOnAttempt> <failStderr>
		counterFile := rest[0]
		succeedOn, _ := strconv.Atoi(rest[1])
		failMsg := rest[2]
		raw, _ := os.ReadFile(counterFile)
		count, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
		count++
		_ = os.WriteFile(counterFile, []byte(strconv.Itoa(count)), 0o644)
		if count < succeedOn {
			fmt.Fprintln(os.Stderr, failMsg)
			os.Exit(3)
		}
		fmt.Fprintf(os.Stdout, "ok on attempt %d\n", count)
		os.Exit(0)
	case "sleep-write":
		// sleep-write <markerFile> <sleepMs>
		marker := rest[0]
		ms, _ := strconv.Atoi(rest[1])
		time.Sleep(time.Duration(ms) * time.Millisecond)
		_ = os.WriteFile(marker, []byte("done"), 0o644)
		os.Exit(0)
	default:
		fmt.Fprintf(os.Stderr, "unknown helper mode: %s\n", mode)
		os.Exit(98)
	}
}

func helperCmd(mode string, extra ...string) []string {
	cmd := []string{os.Args[0], "-test.run=^TestHelperProcess$", "--", mode}
	cmd = append(cmd, extra...)
	return cmd
}

func withHelperEnv(t *testing.T) {
	t.Helper()
	t.Setenv("WMORE_TEST_HELPER", "1")
}

type autoCloseReader struct {
	rc     io.ReadCloser
	closed bool
}

func (a *autoCloseReader) Read(p []byte) (int, error) {
	n, err := a.rc.Read(p)
	if err == io.EOF && !a.closed {
		_ = a.rc.Close()
		a.closed = true
	}
	return n, err
}

func lastNonEmptyLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line != "" {
			return line
		}
	}
	return ""
}

func TestSpongeOverwriteAppendSpillAndBinary(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "data.txt")

	// 1. Seed file and simulate reading from it before passing through sponge.
	initial := []byte("alpha\nbeta\ngamma\n")
	if err := os.WriteFile(target, initial, 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(target)
	if err != nil {
		t.Fatal(err)
	}
	closeOnEOF := &autoCloseReader{rc: f}

	// Reading from the live open file (closed upon EOF, just like `cat`) proves
	// sponge does not truncate target before EOF.
	var stdout, stderr bytes.Buffer
	transformed := io.MultiReader(closeOnEOF, strings.NewReader("delta\n"))
	code := Run([]string{"sponge", target}, transformed, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("sponge overwrite failed: code=%d stderr=%s", code, stderr.String())
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	want := "alpha\nbeta\ngamma\ndelta\n"
	if string(got) != want {
		t.Fatalf("got %q, want %q", string(got), want)
	}

	// 2. Append mode (-a).
	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"sponge", "-a", target}, strings.NewReader("epsilon\n"), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("sponge -a failed: code=%d stderr=%s", code, stderr.String())
	}
	got, _ = os.ReadFile(target)
	if string(got) != want+"epsilon\n" {
		t.Fatalf("append got %q, want %q", string(got), want+"epsilon\n")
	}

	// 3. Spillover path & binary safety (force threshold down to 1 KiB).
	oldThreshold := defaultSpongeThreshold
	defaultSpongeThreshold = 1024
	defer func() { defaultSpongeThreshold = oldThreshold }()

	binData := make([]byte, 256*1024)
	for i := range binData {
		binData[i] = byte(i % 256)
	}
	binTarget := filepath.Join(dir, "binary.dat")
	stderr.Reset()
	code = Run([]string{"sponge", binTarget}, bytes.NewReader(binData), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("sponge spill failed: code=%d stderr=%s", code, stderr.String())
	}
	gotBin, err := os.ReadFile(binTarget)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotBin, binData) {
		t.Fatalf("binary mismatch: got %d bytes, want %d bytes", len(gotBin), len(binData))
	}

	// Verify no leftover temp files remain.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".wmore-sponge-") {
			t.Fatalf("leftover temp file found: %s", e.Name())
		}
	}

	// 4. No file argument emits to stdout.
	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"sponge"}, strings.NewReader("stdout-only"), &stdout, &stderr)
	if code != 0 || stdout.String() != "stdout-only" {
		t.Fatalf("sponge stdout mode failed: code=%d out=%q err=%q", code, stdout.String(), stderr.String())
	}
}

func TestTSFormatsAndLongLines(t *testing.T) {
	// 1. Default format.
	var out, errBuf bytes.Buffer
	code := Run([]string{"ts"}, strings.NewReader("hello\nworld\r\nno-newline"), &out, &errBuf)
	if code != 0 {
		t.Fatalf("ts default failed: code=%d err=%s", code, errBuf.String())
	}
	lines := strings.Split(out.String(), "\n")
	defaultRe := regexp.MustCompile(`^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}\.\d{3} `)
	if !defaultRe.MatchString(lines[0]) || !strings.HasSuffix(lines[0], "hello") {
		t.Fatalf("unexpected default ts line 0: %q", lines[0])
	}
	if !strings.HasSuffix(lines[1], "world\r") {
		t.Fatalf("expected CRLF preserved in line 1, got: %q", lines[1])
	}
	if !strings.HasSuffix(lines[2], "no-newline") {
		t.Fatalf("expected final line without newline, got: %q", lines[2])
	}

	// 2. strftime format (%Y/%m/%d %H:%M:%S).
	out.Reset()
	code = Run([]string{"ts", "%Y/%m/%d %H:%M:%S"}, strings.NewReader("msg\n"), &out, &errBuf)
	if code != 0 {
		t.Fatalf("ts strftime failed: %d", code)
	}
	strftimeRe := regexp.MustCompile(`^\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2} msg\n$`)
	if !strftimeRe.MatchString(out.String()) {
		t.Fatalf("unexpected strftime output: %q", out.String())
	}

	// 3. --iso --utc.
	out.Reset()
	code = Run([]string{"ts", "--iso", "--utc"}, strings.NewReader("utc-msg\n"), &out, &errBuf)
	if code != 0 {
		t.Fatalf("ts --iso --utc failed: %d", code)
	}
	isoRe := regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z utc-msg\n$`)
	if !isoRe.MatchString(out.String()) {
		t.Fatalf("unexpected iso utc output: %q", out.String())
	}

	// 4. -i and -s modes.
	out.Reset()
	code = Run([]string{"ts", "-i", "-s"}, strings.NewReader("a\nb\n"), &out, &errBuf)
	if code != 0 {
		t.Fatalf("ts -i -s failed: %d", code)
	}
	isRe := regexp.MustCompile(`^\+\d{2}:\d{2}:\d{2}\.\d{3} \d{2}:\d{2}:\d{2}\.\d{3} a\n`)
	if !isRe.MatchString(out.String()) {
		t.Fatalf("unexpected -i -s output: %q", out.String())
	}

	// 5. Super long line (>128 KB) without truncation.
	longPayload := strings.Repeat("X", 140*1024)
	out.Reset()
	code = Run([]string{"ts"}, strings.NewReader(longPayload+"\n"), &out, &errBuf)
	if code != 0 {
		t.Fatalf("ts long line failed: %d", code)
	}
	if !strings.Contains(out.String(), longPayload) {
		t.Fatalf("ts truncated long line: got len %d", out.Len())
	}
}

func TestChronicBehavior(t *testing.T) {
	withHelperEnv(t)

	// 1. Success -> silent.
	var out, errBuf bytes.Buffer
	args := append([]string{"chronic", "--"}, helperCmd("echo-exit", "0", "loud-out\n", "loud-err\n")...)
	code := Run(args, strings.NewReader(""), &out, &errBuf)
	if code != 0 || out.Len() != 0 || errBuf.Len() != 0 {
		t.Fatalf("expected silent success, got code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	// 2. Failure -> emit both and preserve exit code.
	out.Reset()
	errBuf.Reset()
	args = append([]string{"chronic", "--"}, helperCmd("echo-exit", "42", "fail-out\n", "fail-err\n")...)
	code = Run(args, strings.NewReader(""), &out, &errBuf)
	if code != 42 || out.String() != "fail-out\n" || errBuf.String() != "fail-err\n" {
		t.Fatalf("unexpected failure result: code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	// 3. -e with exit 0 and non-empty stderr -> emit and return 2.
	out.Reset()
	errBuf.Reset()
	args = append([]string{"chronic", "-e", "--"}, helperCmd("echo-exit", "0", "out-e\n", "warn-e\n")...)
	code = Run(args, strings.NewReader(""), &out, &errBuf)
	if code != 2 || out.String() != "out-e\n" || errBuf.String() != "warn-e\n" {
		t.Fatalf("unexpected -e result: code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	// 4. -v verbose mode.
	out.Reset()
	errBuf.Reset()
	args = append([]string{"chronic", "-v", "--"}, helperCmd("echo-exit", "7", "vout", "verr")...)
	code = Run(args, strings.NewReader(""), &out, &errBuf)
	if code != 7 {
		t.Fatalf("expected code 7, got %d", code)
	}
	got := out.String()
	if !strings.Contains(got, "STDOUT:\nvout\n") || !strings.Contains(got, "STDERR:\nverr\n") || !strings.Contains(got, "RETVAL: 7\n") {
		t.Fatalf("unexpected -v output: %q", got)
	}
}

func TestRetryBackoffRegexAndTimeout(t *testing.T) {
	withHelperEnv(t)
	dir := t.TempDir()

	// 1. Fail twice, succeed on 3rd attempt.
	counter := filepath.Join(dir, "counter.txt")
	var out, errBuf bytes.Buffer
	args := append([]string{
		"retry", "--max", "3", "--delay", "20ms", "--backoff", "2.0", "--json-summary", "--quiet", "--",
	}, helperCmd("flaky", counter, "3", "transient timeout")...)
	start := time.Now()
	code := Run(args, strings.NewReader(""), &out, &errBuf)
	elapsed := time.Since(start)
	if code != 0 {
		t.Fatalf("retry expected success, got code=%d stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "ok on attempt 3") {
		t.Fatalf("unexpected stdout: %q", out.String())
	}
	if elapsed < 50*time.Millisecond {
		t.Fatalf("expected backoff delay >= 50ms, got %s", elapsed)
	}
	var summary retrySummary
	if err := json.Unmarshal([]byte(lastNonEmptyLine(errBuf.String())), &summary); err != nil {
		t.Fatalf("invalid json summary %q: %v", errBuf.String(), err)
	}
	if summary.Attempts != 3 || !summary.Succeeded || summary.ExitCode != 0 {
		t.Fatalf("unexpected summary: %+v", summary)
	}

	// 2. --match-stderr mismatch aborts immediately after attempt 1.
	counter2 := filepath.Join(dir, "counter2.txt")
	out.Reset()
	errBuf.Reset()
	args = append([]string{
		"retry", "--max", "4", "--delay", "10ms", "--match-stderr", "network down", "--json-summary", "--quiet", "--",
	}, helperCmd("flaky", counter2, "4", "syntax error")...)
	code = Run(args, strings.NewReader(""), &out, &errBuf)
	if code != 3 {
		t.Fatalf("expected exit 3, got %d", code)
	}
	rawCount, _ := os.ReadFile(counter2)
	if strings.TrimSpace(string(rawCount)) != "1" {
		t.Fatalf("expected exactly 1 attempt on regex mismatch, got %q", string(rawCount))
	}
	var summary2 retrySummary
	_ = json.Unmarshal([]byte(lastNonEmptyLine(errBuf.String())), &summary2)
	if !summary2.AbortedEarly || summary2.Attempts != 1 {
		t.Fatalf("expected early abort summary, got %+v", summary2)
	}

	// 3. --timeout kills process tree cleanly and returns 124 without marker file being written.
	marker := filepath.Join(dir, "marker.txt")
	out.Reset()
	errBuf.Reset()
	args = append([]string{
		"retry", "--max", "1", "--timeout", "100ms", "--quiet", "--",
	}, helperCmd("sleep-write", marker, "800")...)
	code = Run(args, strings.NewReader(""), &out, &errBuf)
	if code != 124 {
		t.Fatalf("expected timeout exit code 124, got %d", code)
	}
	time.Sleep(900 * time.Millisecond)
	if _, err := os.Stat(marker); err == nil {
		t.Fatalf("marker file was created; timed-out process was not terminated")
	}
}

func TestIfneBehavior(t *testing.T) {
	withHelperEnv(t)
	dir := t.TempDir()

	// 1. Non-empty stdin runs command and forwards all bytes.
	var out, errBuf bytes.Buffer
	args := append([]string{"ifne", "--"}, helperCmd("cat")...)
	code := Run(args, strings.NewReader("payload-123"), &out, &errBuf)
	if code != 0 || out.String() != "payload-123" {
		t.Fatalf("ifne non-empty failed: code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	// 2. Empty stdin skips command completely.
	marker := filepath.Join(dir, "should-not-exist.txt")
	out.Reset()
	errBuf.Reset()
	args = append([]string{"ifne", "--"}, helperCmd("write-file", marker, "bad")...)
	code = Run(args, strings.NewReader(""), &out, &errBuf)
	if code != 0 {
		t.Fatalf("ifne empty failed: code=%d err=%q", code, errBuf.String())
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatalf("ifne ran command on empty stdin")
	}

	// 3. -n empty stdin runs command.
	marker2 := filepath.Join(dir, "must-exist.txt")
	args = append([]string{"ifne", "-n", "--"}, helperCmd("write-file", marker2, "ok")...)
	code = Run(args, strings.NewReader(""), &out, &errBuf)
	if code != 0 {
		t.Fatalf("ifne -n empty failed: code=%d err=%q", code, errBuf.String())
	}
	data, err := os.ReadFile(marker2)
	if err != nil || string(data) != "ok" {
		t.Fatalf("ifne -n did not run command on empty stdin: err=%v data=%q", err, string(data))
	}

	// 4. -n non-empty stdin passes through unchanged and does not run command.
	marker3 := filepath.Join(dir, "must-not-exist.txt")
	out.Reset()
	errBuf.Reset()
	args = append([]string{"ifne", "-n", "--"}, helperCmd("write-file", marker3, "nope")...)
	code = Run(args, strings.NewReader("keep-me"), &out, &errBuf)
	if code != 0 || out.String() != "keep-me" {
		t.Fatalf("ifne -n non-empty failed: code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}
	if _, err := os.Stat(marker3); err == nil {
		t.Fatalf("ifne -n ran command on non-empty stdin")
	}
}

func TestPeeFanOut(t *testing.T) {
	dir := t.TempDir()
	out1 := filepath.Join(dir, "out1.txt")
	out2 := filepath.Join(dir, "out2.txt")
	payload := "line-one\nline-two\nline-three\n"

	var cmd1, cmd2 string
	var shell string
	if runtime.GOOS == "windows" {
		shell = "powershell"
		cmd1 = fmt.Sprintf(`[IO.File]::WriteAllText('%s', [Console]::In.ReadToEnd())`, out1)
		cmd2 = fmt.Sprintf(`[IO.File]::WriteAllText('%s', [Console]::In.ReadToEnd())`, out2)
	} else {
		shell = "sh"
		cmd1 = fmt.Sprintf("cat > '%s'", out1)
		cmd2 = fmt.Sprintf("cat > '%s'", out2)
	}

	var stdout, stderr bytes.Buffer
	code := Run([]string{"pee", "--shell", shell, cmd1, cmd2}, strings.NewReader(payload), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("pee failed: code=%d stderr=%s", code, stderr.String())
	}

	got1, err := os.ReadFile(out1)
	if err != nil {
		t.Fatalf("read out1: %v", err)
	}
	got2, err := os.ReadFile(out2)
	if err != nil {
		t.Fatalf("read out2: %v", err)
	}
	if string(got1) != payload || string(got2) != payload {
		t.Fatalf("pee mismatch:\nout1=%q\nout2=%q\nwant=%q", string(got1), string(got2), payload)
	}
}

func TestInitShellWrappers(t *testing.T) {
	for _, sh := range []string{"powershell", "pwsh", "bash"} {
		var out, errBuf bytes.Buffer
		code := Run([]string{"init", sh}, strings.NewReader(""), &out, &errBuf)
		if code != 0 {
			t.Fatalf("init %s failed: code=%d err=%s", sh, code, errBuf.String())
		}
		text := out.String()
		for _, fn := range []string{"sponge", "ts", "chronic", "retry", "ifne", "pee"} {
			if !strings.Contains(text, fn) {
				t.Fatalf("init %s missing function %q", sh, fn)
			}
		}
	}
}
