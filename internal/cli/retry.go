package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"math/rand"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type retrySummary struct {
	Attempts          int   `json:"attempts"`
	MaxAttempts       int   `json:"max_attempts"`
	ExitCode          int   `json:"exit_code"`
	Succeeded         bool  `json:"succeeded"`
	TimedOutAttempts  int   `json:"timed_out_attempts"`
	AbortedEarly      bool  `json:"aborted_early"`
	ElapsedMs         int64 `json:"elapsed_ms"`
}

func runRetry(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("retry", flag.ContinueOnError)
	fs.SetOutput(stderr)
	maxAttempts := fs.Int("max", 3, "maximum number of attempts")
	delay := fs.Duration("delay", 500*time.Millisecond, "initial backoff delay")
	maxDelay := fs.Duration("max-delay", 30*time.Second, "maximum backoff delay cap")
	backoff := fs.Float64("backoff", 2.0, "exponential backoff multiplier")
	jitter := fs.Bool("jitter", false, "add random jitter to retry delays")
	timeout := fs.Duration("timeout", 0, "per-attempt timeout (0 disables timeout)")
	matchStderr := fs.String("match-stderr", "", "only retry when stderr matches this regex")
	matchStdout := fs.String("match-stdout", "", "only retry when stdout matches this regex")
	retryCodesRaw := fs.String("retry-codes", "", "comma-separated exit codes eligible for retry")
	quiet := fs.Bool("quiet", false, "suppress retry progress messages on stderr")
	jsonSummary := fs.Bool("json-summary", false, "emit JSON retry summary to stderr")

	fs.Usage = func() {
		fmt.Fprint(stderr, `Usage: wmore retry [options] -- <cmd> [args...]

Retry a command with exponential backoff, jitter, regex guards, and per-attempt
timeouts that terminate the entire process tree (Windows Job Object / Unix PGID).

Options:
  --max <N>               Maximum attempts (default 3)
  --delay <dur>           Initial backoff delay (default 500ms)
  --max-delay <dur>       Maximum backoff delay cap (default 30s)
  --backoff <float>       Exponential backoff multiplier (default 2.0)
  --jitter                Add random jitter to backoff delays
  --timeout <dur>         Per-attempt timeout (0 disables timeout)
  --match-stderr <regex>  Only retry if stderr matches regex
  --match-stdout <regex>  Only retry if stdout matches regex
  --retry-codes <csv>     Only retry if exit code is in comma-separated list
  --quiet                 Suppress retry progress messages
  --json-summary          Write JSON summary statistics to stderr
`)
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 1
	}

	cmdArgs := stripLeadingDashDash(fs.Args())
	if len(cmdArgs) == 0 {
		fmt.Fprintln(stderr, "wmore retry: missing command")
		fs.Usage()
		return 1
	}

	if *maxAttempts < 1 {
		fmt.Fprintln(stderr, "wmore retry: --max must be >= 1")
		return 1
	}
	if *delay < 0 {
		fmt.Fprintln(stderr, "wmore retry: --delay must be >= 0")
		return 1
	}
	if *maxDelay < 0 {
		fmt.Fprintln(stderr, "wmore retry: --max-delay must be >= 0")
		return 1
	}
	if *backoff < 1.0 || math.IsNaN(*backoff) || math.IsInf(*backoff, 0) {
		fmt.Fprintln(stderr, "wmore retry: --backoff must be a finite number >= 1.0")
		return 1
	}
	if *timeout < 0 {
		fmt.Fprintln(stderr, "wmore retry: --timeout must be >= 0")
		return 1
	}

	var stderrRe, stdoutRe *regexp.Regexp
	var err error
	if *matchStderr != "" {
		stderrRe, err = regexp.Compile(*matchStderr)
		if err != nil {
			fmt.Fprintf(stderr, "wmore retry: invalid --match-stderr regex: %v\n", err)
			return 1
		}
	}
	if *matchStdout != "" {
		stdoutRe, err = regexp.Compile(*matchStdout)
		if err != nil {
			fmt.Fprintf(stderr, "wmore retry: invalid --match-stdout regex: %v\n", err)
			return 1
		}
	}

	retryCodes, err := parseRetryCodes(*retryCodesRaw)
	if err != nil {
		fmt.Fprintf(stderr, "wmore retry: invalid --retry-codes: %v\n", err)
		return 1
	}

	startTime := time.Now()
	summary := retrySummary{
		MaxAttempts: *maxAttempts,
	}
	rng := rand.New(rand.NewSource(time.Now().UnixNano()))

	var lastCode int
	for attempt := 1; attempt <= *maxAttempts; attempt++ {
		summary.Attempts = attempt

		code, timedOut, outBytes, errBytes := runAttemptWithTimeout(
			cmdArgs,
			stdin,
			stdout,
			stderr,
			*timeout,
			stdoutRe != nil,
			stderrRe != nil,
		)
		lastCode = code
		if timedOut {
			summary.TimedOutAttempts++
		}

		if code == 0 && !timedOut {
			summary.Succeeded = true
			break
		}

		if attempt == *maxAttempts {
			break
		}

		// Evaluate retry eligibility guards.
		if len(retryCodes) > 0 && !retryCodes[code] {
			summary.AbortedEarly = true
			if !*quiet {
				fmt.Fprintf(stderr, "wmore retry: exit code %d not in --retry-codes, aborting\n", code)
			}
			break
		}
		if stderrRe != nil && !stderrRe.Match(errBytes) {
			summary.AbortedEarly = true
			if !*quiet {
				fmt.Fprintf(stderr, "wmore retry: stderr did not match %q, aborting\n", *matchStderr)
			}
			break
		}
		if stdoutRe != nil && !stdoutRe.Match(outBytes) {
			summary.AbortedEarly = true
			if !*quiet {
				fmt.Fprintf(stderr, "wmore retry: stdout did not match %q, aborting\n", *matchStdout)
			}
			break
		}

		waitDur := computeBackoff(*delay, *maxDelay, *backoff, attempt, *jitter, rng)
		if !*quiet {
			reason := fmt.Sprintf("exit %d", code)
			if timedOut {
				reason = fmt.Sprintf("timeout after %s", *timeout)
			}
			fmt.Fprintf(stderr, "wmore retry: attempt %d/%d failed (%s), retrying in %s\n",
				attempt, *maxAttempts, reason, waitDur.Round(time.Millisecond))
		}
		if waitDur > 0 {
			time.Sleep(waitDur)
		}
	}

	summary.ExitCode = lastCode
	summary.ElapsedMs = time.Since(startTime).Milliseconds()

	if *jsonSummary {
		if data, marshalErr := json.Marshal(summary); marshalErr == nil {
			fmt.Fprintf(stderr, "%s\n", data)
		}
	}

	return lastCode
}

func runAttemptWithTimeout(
	cmdArgs []string,
	stdin io.Reader,
	stdout, stderr io.Writer,
	timeout time.Duration,
	captureStdout, captureStderr bool,
) (exitCode int, timedOut bool, capturedOut, capturedErr []byte) {
	cmd := exec.Command(cmdArgs[0], cmdArgs[1:]...)
	cmd.Stdin = stdin
	prepareCommandForTreeKill(cmd)

	var outBuf, errBuf bytes.Buffer
	if captureStdout {
		cmd.Stdout = io.MultiWriter(stdout, &outBuf)
	} else {
		cmd.Stdout = stdout
	}
	if captureStderr {
		cmd.Stderr = io.MultiWriter(stderr, &errBuf)
	} else {
		cmd.Stderr = stderr
	}

	if err := cmd.Start(); err != nil {
		fmt.Fprintf(stderr, "wmore retry: failed to start %q: %v\n", cmdArgs[0], err)
		return 1, false, outBuf.Bytes(), errBuf.Bytes()
	}

	proc := attachProcessTree(cmd)
	defer proc.close()

	waitCh := make(chan error, 1)
	go func() {
		waitCh <- cmd.Wait()
	}()

	if timeout <= 0 {
		err := <-waitCh
		return exitCodeFromError(err), false, outBuf.Bytes(), errBuf.Bytes()
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	select {
	case err := <-waitCh:
		return exitCodeFromError(err), false, outBuf.Bytes(), errBuf.Bytes()
	case <-ctx.Done():
		proc.killTree()
		<-waitCh
		return 124, true, outBuf.Bytes(), errBuf.Bytes()
	}
}

func computeBackoff(initial, maxCap time.Duration, factor float64, attempt int, jitter bool, rng *rand.Rand) time.Duration {
	if initial <= 0 {
		return 0
	}
	mult := math.Pow(factor, float64(attempt-1))
	d := float64(initial) * mult
	if maxCap > 0 && d > float64(maxCap) {
		d = float64(maxCap)
	}
	if jitter && d > 0 {
		// Random factor in [0.5, 1.5) capped at maxCap.
		d *= 0.5 + rng.Float64()
		if maxCap > 0 && d > float64(maxCap) {
			d = float64(maxCap)
		}
	}
	return time.Duration(d)
}

func parseRetryCodes(raw string) (map[int]bool, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	codes := make(map[int]bool)
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		code, err := strconv.Atoi(part)
		if err != nil {
			return nil, fmt.Errorf("invalid integer %q", part)
		}
		codes[code] = true
	}
	return codes, nil
}
