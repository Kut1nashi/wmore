package cli

import (
	"fmt"
	"io"
	"strings"
)

func runInit(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "Usage: wmore init <powershell|pwsh|bash>")
		return 1
	}

	switch strings.ToLower(strings.TrimSpace(args[0])) {
	case "powershell", "pwsh":
		fmt.Fprint(stdout, `# wmore shell integration for PowerShell
# Add to $PROFILE:  wmore init powershell | Invoke-Expression
$script:WmoreBin = (Get-Command wmore -CommandType Application -ErrorAction SilentlyContinue).Source
if (-not $script:WmoreBin) { $script:WmoreBin = "wmore" }

function sponge  { if ($MyInvocation.ExpectingInput) { $input | & $script:WmoreBin sponge @args }  else { & $script:WmoreBin sponge @args } }
function ts      { if ($MyInvocation.ExpectingInput) { $input | & $script:WmoreBin ts @args }      else { & $script:WmoreBin ts @args } }
function ifne    { if ($MyInvocation.ExpectingInput) { $input | & $script:WmoreBin ifne @args }    else { & $script:WmoreBin ifne @args } }
function pee     { if ($MyInvocation.ExpectingInput) { $input | & $script:WmoreBin pee @args }     else { & $script:WmoreBin pee @args } }
function chronic { & $script:WmoreBin chronic @args }
function retry   { & $script:WmoreBin retry @args }
`)
		return 0
	case "bash":
		fmt.Fprint(stdout, `# wmore shell integration for bash
# Add to ~/.bashrc:  eval "$(wmore init bash)"
_wmore_bin="$(command -v wmore || echo wmore)"

sponge()  { "$_wmore_bin" sponge "$@"; }
ts()      { "$_wmore_bin" ts "$@"; }
chronic() { "$_wmore_bin" chronic "$@"; }
retry()   { "$_wmore_bin" retry "$@"; }
ifne()    { "$_wmore_bin" ifne "$@"; }
pee()     { "$_wmore_bin" pee "$@"; }
`)
		return 0
	default:
		fmt.Fprintf(stderr, "wmore init: unsupported shell %q (expected powershell, pwsh, or bash)\n", args[0])
		return 1
	}
}
