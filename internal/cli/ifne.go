package cli

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os/exec"
)

func runIfne(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("ifne", flag.ContinueOnError)
	fs.SetOutput(stderr)
	negate := fs.Bool("n", false, "run command only if standard input IS empty")
	fs.Usage = func() {
		fmt.Fprint(stderr, `Usage: wmore ifne [-n] [--] <cmd> [args...]

Run <cmd> only if standard input is not empty, passing the entire stdin stream
through untouched. If stdin is empty, exit 0 without running <cmd>.

Options:
  -n   Invert behavior: run <cmd> only if standard input IS empty.
       If stdin is non-empty, pass it through to stdout untouched.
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
		fmt.Fprintln(stderr, "wmore ifne: missing command")
		fs.Usage()
		return 1
	}

	reader := bufio.NewReader(stdin)
	peeked, err := reader.Peek(1)
	hasData := len(peeked) > 0
	if !hasData && err != nil && !errors.Is(err, io.EOF) {
		fmt.Fprintf(stderr, "wmore ifne: read stdin: %v\n", err)
		return 1
	}

	if *negate {
		if hasData {
			if _, copyErr := io.Copy(stdout, reader); copyErr != nil {
				fmt.Fprintf(stderr, "wmore ifne: pass through stdin: %v\n", copyErr)
				return 1
			}
			return 0
		}
	} else {
		if !hasData {
			return 0
		}
	}

	cmd := exec.Command(cmdArgs[0], cmdArgs[1:]...)
	if hasData {
		cmd.Stdin = reader
	}
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	runErr := cmd.Run()
	if runErr != nil {
		var exitErr *exec.ExitError
		if !errors.As(runErr, &exitErr) {
			fmt.Fprintf(stderr, "wmore ifne: %v\n", runErr)
		}
	}
	return exitCodeFromError(runErr)
}
