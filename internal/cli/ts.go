package cli

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"
)

const defaultTSLayout = "2006-01-02 15:04:05.000"
const isoTSLayout = "2006-01-02T15:04:05.000Z07:00"

func runTS(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("ts", flag.ContinueOnError)
	fs.SetOutput(stderr)
	incremental := fs.Bool("i", false, "timestamp incrementally since the previous line")
	sinceStart := fs.Bool("s", false, "timestamp elapsed time since wmore ts started")
	relative := fs.Bool("r", false, "parse leading RFC3339/ISO timestamps and print relative age")
	iso := fs.Bool("iso", false, "use RFC3339 millisecond format")
	utc := fs.Bool("utc", false, "format timestamps in UTC")
	fs.Usage = func() {
		_, _ = io.WriteString(stderr, `Usage: wmore ts [-i] [-s] [-r] [--iso] [--utc] [format]

Prefix each line from standard input with a timestamp and flush immediately.
Supports arbitrarily long lines (no 64 KB truncation) and handles CRLF/LF.
Custom [format] accepts Go time layouts or common strftime tokens (%Y-%m-%d %H:%M:%S, %.S).

Options:
  -i      Print elapsed time since previous line (+HH:MM:SS.mmm)
  -s      Print elapsed time since start (HH:MM:SS.mmm)
  -r      Convert leading RFC3339/ISO timestamps to relative age (or elapsed time)
  --iso   Use RFC3339 millisecond timestamps
  --utc   Use UTC instead of local time
`)
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 1
	}

	if fs.NArg() > 1 {
		fmt.Fprintln(stderr, "wmore ts: expected at most one format argument")
		return 1
	}

	layout := defaultTSLayout
	hasCustomFormat := fs.NArg() == 1
	if hasCustomFormat {
		layout = convertStrftimeIfNeeded(fs.Arg(0))
	} else if *iso {
		layout = isoTSLayout
	}

	reader := bufio.NewReaderSize(stdin, 64*1024)
	start := time.Now()
	prev := start
	first := true

	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 {
			now := time.Now()
			if *utc {
				now = now.UTC()
			}

			var outLine string
			switch {
			case *relative:
				outLine = formatRelativeLine(line, now, start)
			case *incremental || *sinceStart:
				var parts []string
				if *incremental {
					delta := time.Duration(0)
					if !first {
						delta = now.Sub(prev)
					}
					parts = append(parts, "+"+formatElapsed(delta))
				}
				if *sinceStart {
					parts = append(parts, formatElapsed(now.Sub(start)))
				}
				if hasCustomFormat || *iso {
					parts = append(parts, now.Format(layout))
				}
				outLine = strings.Join(parts, " ") + " " + string(line)
			default:
				outLine = now.Format(layout) + " " + string(line)
			}

			if _, err := io.WriteString(stdout, outLine); err != nil {
				fmt.Fprintf(stderr, "wmore ts: write output: %v\n", err)
				return 1
			}
			prev = now
			first = false
		}

		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			fmt.Fprintf(stderr, "wmore ts: read stdin: %v\n", readErr)
			return 1
		}
	}

	return 0
}

func formatElapsed(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	ms := d.Milliseconds()
	hours := ms / 3600000
	ms %= 3600000
	minutes := ms / 60000
	ms %= 60000
	seconds := ms / 1000
	ms %= 1000
	return fmt.Sprintf("%02d:%02d:%02d.%03d", hours, minutes, seconds, ms)
}

func formatRelativeLine(raw []byte, now, start time.Time) string {
	line := string(raw)
	if len(line) >= 19 {
		candidate := line
		if sp := strings.IndexAny(line, " \t\r\n"); sp > 0 {
			candidate = line[:sp]
		}
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05"} {
			if t, err := time.Parse(layout, candidate); err == nil {
				age := now.Sub(t).Round(time.Millisecond)
				if age < 0 {
					age = 0
				}
				return formatHumanDuration(age) + " ago " + line
			}
		}
	}
	return formatHumanDuration(now.Sub(start).Round(time.Millisecond)) + " " + line
}

func formatHumanDuration(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	hours := int(d.Hours())
	if hours < 48 {
		return fmt.Sprintf("%dh%02dm", hours, int(d.Minutes())%60)
	}
	return fmt.Sprintf("%dd%02dh", hours/24, hours%24)
}

// convertStrftimeIfNeeded maps common strftime specifiers to Go time layout tokens.
func convertStrftimeIfNeeded(format string) string {
	if !strings.Contains(format, "%") {
		return format
	}

	var b strings.Builder
	b.Grow(len(format) + 8)
	for i := 0; i < len(format); i++ {
		if format[i] != '%' || i+1 >= len(format) {
			b.WriteByte(format[i])
			continue
		}
		i++
		switch format[i] {
		case '%':
			b.WriteByte('%')
		case 'Y':
			b.WriteString("2006")
		case 'y':
			b.WriteString("06")
		case 'm':
			b.WriteString("01")
		case 'd':
			b.WriteString("02")
		case 'H':
			b.WriteString("15")
		case 'I':
			b.WriteString("03")
		case 'M':
			b.WriteString("04")
		case 'S':
			b.WriteString("05")
		case '.':
			if i+1 < len(format) && (format[i+1] == 'S' || format[i+1] == 's') {
				b.WriteString("05.000")
				i++
			} else {
				b.WriteString("%.")
			}
		case 'L':
			b.WriteString("000")
		case 'p':
			b.WriteString("PM")
		case 'z':
			b.WriteString("-0700")
		case 'Z':
			b.WriteString("MST")
		case 'b':
			b.WriteString("Jan")
		case 'B':
			b.WriteString("January")
		case 'a':
			b.WriteString("Mon")
		case 'A':
			b.WriteString("Monday")
		case 'F':
			b.WriteString("2006-01-02")
		case 'T':
			b.WriteString("15:04:05")
		default:
			b.WriteByte('%')
			b.WriteByte(format[i])
		}
	}
	return b.String()
}
