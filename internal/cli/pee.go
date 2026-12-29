package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"strings"
	"sync"
)

type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

type peeChild struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	alive bool
	done  chan int
}

func closePeePipes(children []*peeChild) {
	for _, cp := range children {
		if cp != nil && cp.alive {
			_ = cp.stdin.Close()
			cp.alive = false
		}
	}
}

func runPee(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("pee", flag.ContinueOnError)
	fs.SetOutput(stderr)
	ignoreSigpipe := fs.Bool("ignore-sigpipe", false, "ignore write errors when a child exits early")
	noFailFast := fs.Bool("no-fail-fast", false, "always wait for and feed all remaining commands even if one fails")
	shell := fs.String("shell", "auto", "shell used to run commands: auto, cmd, powershell, pwsh, sh, none")
	fs.Usage = func() {
		fmt.Fprint(stderr, `Usage: wmore pee [--ignore-sigpipe] [--no-fail-fast] [--shell <name>] "<cmd1>" ["<cmd2>" ...]

Read standard input once and concurrently feed a copy to each subcommand's stdin.
Subcommand stdout and stderr are safely synchronized to parent stdout and stderr.
Returns the first non-zero exit code (or 0 if all commands succeed).

Options:
  --ignore-sigpipe   Ignore broken-pipe errors if a subcommand exits before EOF
  --no-fail-fast     Continue feeding remaining subcommands on write errors
  --shell <name>     Shell runner: auto (default), cmd, powershell, pwsh, sh, none
`)
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 1
	}

	commands := stripLeadingDashDash(fs.Args())
	if len(commands) == 0 {
		fmt.Fprintln(stderr, "wmore pee: expected at least one command")
		fs.Usage()
		return 1
	}

	shellMode := strings.ToLower(strings.TrimSpace(*shell))
	if shellMode == "auto" {
		if runtime.GOOS == "windows" {
			shellMode = "cmd"
		} else {
			shellMode = "sh"
		}
	}

	syncOut := &syncWriter{w: stdout}
	syncErr := &syncWriter{w: stderr}

	children := make([]*peeChild, len(commands))
	for i, cmdStr := range commands {
		cmd, err := buildShellCommand(shellMode, cmdStr)
		if err != nil {
			fmt.Fprintf(stderr, "wmore pee: %v\n", err)
			closePeePipes(children)
			return 1
		}
		pipe, err := cmd.StdinPipe()
		if err != nil {
			fmt.Fprintf(stderr, "wmore pee: create stdin pipe for %q: %v\n", cmdStr, err)
			closePeePipes(children)
			return 1
		}
		cmd.Stdout = syncOut
		cmd.Stderr = syncErr

		if err := cmd.Start(); err != nil {
			_ = pipe.Close()
			fmt.Fprintf(stderr, "wmore pee: start %q: %v\n", cmdStr, err)
			children[i] = &peeChild{done: make(chan int, 1)}
			children[i].done <- 1
			close(children[i].done)
			continue
		}

		cp := &peeChild{
			cmd:   cmd,
			stdin: pipe,
			alive: true,
			done:  make(chan int, 1),
		}
		children[i] = cp

		go func(c *peeChild) {
			err := c.cmd.Wait()
			c.done <- exitCodeFromError(err)
			close(c.done)
		}(cp)
	}

	// Broadcast stdin to all live children.
	buf := make([]byte, 32*1024)
	var pipeErr bool
	for {
		n, readErr := stdin.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			for _, cp := range children {
				if cp == nil || !cp.alive {
					continue
				}
				if _, wErr := cp.stdin.Write(chunk); wErr != nil {
					_ = cp.stdin.Close()
					cp.alive = false
					if !*ignoreSigpipe && !*noFailFast {
						pipeErr = true
					}
				}
			}
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) {
				fmt.Fprintf(stderr, "wmore pee: read stdin: %v\n", readErr)
				pipeErr = true
			}
			break
		}
	}

	// Close all remaining child stdin pipes so they see EOF.
	for _, cp := range children {
		if cp != nil && cp.alive {
			_ = cp.stdin.Close()
			cp.alive = false
		}
	}

	// Wait for all children and return the first non-zero exit code.
	firstNonZero := 0
	for _, cp := range children {
		if cp == nil {
			continue
		}
		code := <-cp.done
		if code != 0 && firstNonZero == 0 {
			firstNonZero = code
		}
	}

	if firstNonZero != 0 {
		return firstNonZero
	}
	if pipeErr && !*ignoreSigpipe {
		return 1
	}
	return 0
}

func buildShellCommand(shellMode, cmdStr string) (*exec.Cmd, error) {
	switch shellMode {
	case "cmd":
		return exec.Command("cmd.exe", "/c", cmdStr), nil
	case "powershell":
		return exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", cmdStr), nil
	case "pwsh":
		return exec.Command("pwsh", "-NoProfile", "-NonInteractive", "-Command", cmdStr), nil
	case "sh":
		return exec.Command("sh", "-c", cmdStr), nil
	case "none":
		parts := strings.Fields(cmdStr)
		if len(parts) == 0 {
			return nil, fmt.Errorf("empty command")
		}
		return exec.Command(parts[0], parts[1:]...), nil
	default:
		return nil, fmt.Errorf("unsupported --shell %q (expected auto, cmd, powershell, pwsh, sh, none)", shellMode)
	}
}
