package cli

import (
	"errors"
	"fmt"
	"io"
	"os/exec"
)

// Version is the semantic version of wmore.
const Version = "0.1.0"

// Run dispatches the requested subcommand and returns the process exit code.
func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stderr)
		return 1
	}

	switch args[0] {
	case "-h", "--help", "help":
		printUsage(stdout)
		return 0
	case "-v", "--version", "version":
		fmt.Fprintf(stdout, "wmore %s\n", Version)
		return 0
	case "sponge":
		return runSponge(args[1:], stdin, stdout, stderr)
	case "ts":
		return runTS(args[1:], stdin, stdout, stderr)
	case "chronic":
		return runChronic(args[1:], stdin, stdout, stderr)
	case "retry":
		return runRetry(args[1:], stdin, stdout, stderr)
	case "ifne":
		return runIfne(args[1:], stdin, stdout, stderr)
	case "pee":
		return runPee(args[1:], stdin, stdout, stderr)
	case "init":
		return runInit(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "wmore: unknown subcommand %q\n\n", args[0])
		printUsage(stderr)
		return 1
	}
}

func printUsage(w io.Writer) {
	fmt.Fprint(w, `wmore - Cross-platform Unix moreutils + smart retry in a single zero-dependency Go binary

Usage:
  wmore <command> [options] [args...]

Commands:
  sponge   Soak up standard input and write safely to a file (atomic replace)
  ts       Timestamp standard input lines in real time
  chronic  Run a command quietly unless it fails (or writes to stderr with -e)
  retry    Retry a command with exponential backoff, jitter, regex match, and timeout
  ifne     Run a command only if standard input is not empty (or empty with -n)
  pee      Tee standard input to multiple subcommand pipes concurrently
  init     Print shell wrapper functions for powershell, pwsh, or bash
  version  Print version information

Run "wmore <command> --help" for command-specific options.
`)
}

// exitCodeFromError extracts the child exit code from an exec error.
func exitCodeFromError(err error) int {
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code := exitErr.ExitCode()
		if code >= 0 {
			return code
		}
		return 1
	}
	return 1
}

// stripLeadingDashDash removes a single leading "--" separator if present.
func stripLeadingDashDash(args []string) []string {
	if len(args) > 0 && args[0] == "--" {
		return args[1:]
	}
	return args
}
