package cli

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// defaultSpongeThreshold is the maximum bytes buffered in memory before spilling
// to a temporary file in the destination directory.
var defaultSpongeThreshold int64 = 8 << 20 // 8 MiB

var renameRetryDelays = []time.Duration{
	10 * time.Millisecond,
	20 * time.Millisecond,
	40 * time.Millisecond,
	80 * time.Millisecond,
	120 * time.Millisecond,
	160 * time.Millisecond,
	200 * time.Millisecond,
	250 * time.Millisecond,
}

func runSponge(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("sponge", flag.ContinueOnError)
	fs.SetOutput(stderr)
	appendMode := fs.Bool("a", false, "append to the file instead of overwriting it")
	appendLong := fs.Bool("append", false, "append to the file instead of overwriting it")
	fs.Usage = func() {
		fmt.Fprint(stderr, `Usage: wmore sponge [-a|--append] [file]

Soak up all standard input until EOF, then write it safely to <file>
(or stdout if no file is given). Buffers up to 8 MiB in memory and spills
to a same-directory temp file for larger streams, using atomic rename with
retry backoff on Windows.

Options:
  -a, --append   Append soaked input to the destination file
`)
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 1
	}

	rest := fs.Args()
	if len(rest) > 1 {
		fmt.Fprintln(stderr, "wmore sponge: expected at most one destination file")
		return 1
	}

	isAppend := *appendMode || *appendLong
	var target string
	if len(rest) == 1 {
		target = rest[0]
	}

	if err := executeSponge(stdin, stdout, target, isAppend, defaultSpongeThreshold); err != nil {
		fmt.Fprintf(stderr, "wmore sponge: %v\n", err)
		return 1
	}
	return 0
}

func executeSponge(stdin io.Reader, stdout io.Writer, target string, appendMode bool, threshold int64) error {
	if threshold <= 0 {
		threshold = defaultSpongeThreshold
	}

	tempDir := ""
	perm := os.FileMode(0o666)
	targetExists := false

	if target != "" {
		absTarget, err := filepath.Abs(target)
		if err != nil {
			return fmt.Errorf("resolve path %q: %w", target, err)
		}
		target = absTarget
		tempDir = filepath.Dir(target)

		if info, statErr := os.Stat(target); statErr == nil {
			targetExists = true
			perm = info.Mode().Perm()
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return fmt.Errorf("stat %q: %w", target, statErr)
		}
	}

	// Read up to threshold+1 bytes into memory first.
	var memBuf bytes.Buffer
	limit := threshold + 1
	n, err := io.Copy(&memBuf, io.LimitReader(stdin, limit))
	if err != nil {
		return fmt.Errorf("read stdin: %w", err)
	}

	var spillFile *os.File
	var spillPath string
	cleanupSpill := func() {
		if spillFile != nil {
			_ = spillFile.Close()
			spillFile = nil
		}
		if spillPath != "" {
			_ = os.Remove(spillPath)
			spillPath = ""
		}
	}
	defer cleanupSpill()

	// If stdin exceeded threshold, spill to a temp file and stream the rest.
	if n > threshold {
		spillFile, err = os.CreateTemp(tempDir, ".wmore-sponge-*")
		if err != nil {
			return fmt.Errorf("create temp file: %w", err)
		}
		spillPath = spillFile.Name()

		if _, err = spillFile.Write(memBuf.Bytes()); err != nil {
			return fmt.Errorf("write temp file: %w", err)
		}
		memBuf.Reset()

		if _, err = io.Copy(spillFile, stdin); err != nil {
			return fmt.Errorf("stream stdin to temp file: %w", err)
		}
	}

	// No target file: emit soaked content to stdout.
	if target == "" {
		if spillFile != nil {
			if _, err = spillFile.Seek(0, io.SeekStart); err != nil {
				return fmt.Errorf("seek temp file: %w", err)
			}
			_, err = io.Copy(stdout, spillFile)
			return err
		}
		_, err = stdout.Write(memBuf.Bytes())
		return err
	}

	// Append mode: open target only after stdin has reached EOF.
	if appendMode {
		f, openErr := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_APPEND, perm)
		if openErr != nil {
			return fmt.Errorf("open %q for append: %w", target, openErr)
		}
		if spillFile != nil {
			if _, err = spillFile.Seek(0, io.SeekStart); err != nil {
				_ = f.Close()
				return fmt.Errorf("seek temp file: %w", err)
			}
			_, err = io.Copy(f, spillFile)
		} else {
			_, err = f.Write(memBuf.Bytes())
		}
		if err != nil {
			_ = f.Close()
			return fmt.Errorf("append to %q: %w", target, err)
		}
		if err = f.Sync(); err != nil {
			_ = f.Close()
			return fmt.Errorf("sync %q: %w", target, err)
		}
		return f.Close()
	}

	// Overwrite mode: ensure content is in a same-directory temp file, then
	// Sync + Close + atomic Rename with retry backoff.
	if spillFile == nil {
		spillFile, err = os.CreateTemp(tempDir, ".wmore-sponge-*")
		if err != nil {
			return fmt.Errorf("create temp file: %w", err)
		}
		spillPath = spillFile.Name()

		if _, err = spillFile.Write(memBuf.Bytes()); err != nil {
			return fmt.Errorf("write temp file: %w", err)
		}
	}

	if targetExists {
		_ = spillFile.Chmod(perm)
	}
	if err = spillFile.Sync(); err != nil {
		return fmt.Errorf("sync temp file: %w", err)
	}
	if err = spillFile.Close(); err != nil {
		spillFile = nil
		return fmt.Errorf("close temp file: %w", err)
	}
	spillFile = nil

	if err = renameWithRetry(spillPath, target); err != nil {
		return fmt.Errorf("replace %q: %w", target, err)
	}
	// Rename succeeded; don't remove destination path.
	spillPath = ""
	return nil
}

func renameWithRetry(src, dst string) error {
	var lastErr error
	for attempt := 0; attempt <= len(renameRetryDelays); attempt++ {
		if err := os.Rename(src, dst); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if attempt < len(renameRetryDelays) {
			time.Sleep(renameRetryDelays[attempt])
		}
	}
	return lastErr
}
