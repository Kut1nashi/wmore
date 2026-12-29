package cli

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os/exec"
)

func runChronic(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("chronic", flag.ContinueOnError)
	fs.SetOutput(stderr)
	errTrigger := fs.Bool("e", false, "treat non-empty stderr as a failure even if exit code is 0")
	verbose := fs.Bool("v", false, "label STDOUT, STDERR, and RETVAL sections when emitting output")
	fs.Usage = func() {
		fmt.Fprint(stderr, `Usage: wmore chronic [-e] [-v] [--] <cmd> [args...]

Run a command quietly, buffering stdout and stderr. Output is emitted only if
the command exits non-zero (or writes to stderr when -e is specified).

Options:
  -e   Trigger output (and exit 2) when stderr is non-empty even if exit code is 0
  -v   Add STDOUT:, STDERR:, and RETVAL: headers to emitted output
`)
	}

	// Stop flag parsing before the first non-flag argument so flags meant for <cmd>
	// are forwarded untouched.
	cmdArgs, parseErr := parseChronicFlags(fs, args)
	if parseErr != nil {
		if errors.Is(parseErr, flag.ErrHelp) {
			return 0
		}
		return 1
	}

	cmdArgs = stripLeadingDashDash(cmdArgs)
	if len(cmdArgs) == 0 {
		fmt.Fprintln(stderr, "wmore chronic: missing command")
		fs.Usage()
		return 1
	}

	cmd := exec.Command(cmdArgs[0], cmdArgs[1:]...)
	cmd.Stdin = stdin
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf

	runErr := cmd.Run()
	exitCode := exitCodeFromError(runErr)
	triggeredByStderr := *errTrigger && exitCode == 0 && errBuf.Len() > 0

	if exitCode == 0 && !triggeredByStderr {
		return 0
	}

	if triggeredByStderr {
		exitCode = 2
	}

	// If the executable itself failed to start, make sure the reason is visible.
	if runErr != nil {
		var exitErr *exec.ExitError
		if !errors.As(runErr, &exitErr) && errBuf.Len() == 0 {
			fmt.Fprintf(&errBuf, "wmore chronic: %v\n", runErr)
		}
	}

	if *verbose {
		fmt.Fprintln(stdout, "STDOUT:")
		_, _ = stdout.Write(outBuf.Bytes())
		if outBuf.Len() > 0 && outBuf.Bytes()[outBuf.Len()-1] != '\n' {
			fmt.Fprintln(stdout)
		}
		fmt.Fprintln(stdout, "STDERR:")
		_, _ = stdout.Write(errBuf.Bytes())
		if errBuf.Len() > 0 && errBuf.Bytes()[errBuf.Len()-1] != '\n' {
			fmt.Fprintln(stdout)
		}
		fmt.Fprintf(stdout, "RETVAL: %d\n", exitCode)
	} else {
		if outBuf.Len() > 0 {
			_, _ = stdout.Write(outBuf.Bytes())
		}
		if errBuf.Len() > 0 {
			_, _ = stderr.Write(errBuf.Bytes())
		}
	}

	return exitCode
}

func parseChronicFlags(fs *flag.FlagSet, args []string) ([]string, error) {
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	return fs.Args(), nil
}
