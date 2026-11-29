// Package cli parses argv for the fx-repro commands.
// scan is implemented; plan, record, status, and export are stubs.
package cli

import (
	"fmt"
	"io"
)

// NotImplemented is the stub result for commands that do not exist yet.
const NotImplemented = "not implemented yet"

// Exit codes. They are part of the documented interface (README, help).
const (
	ExitOK             = 0 // success, or help was printed
	ExitNotImplemented = 1 // the command is a stub
	ExitUsage          = 2 // unknown command or flag, wrong arguments
	ExitIssues         = 3 // scan finished and found missing dependencies or cycles
	ExitIO             = 4 // the resources directory is missing or unreadable
)

const exitCodesText = `Exit codes:
  0  success (scan: no missing dependencies or cycles; warnings may be listed)
  1  command not implemented yet
  2  usage error: unknown command or flag, wrong number of arguments
  3  scan finished and found missing dependencies or dependency cycles
  4  the resources directory does not exist, is not a directory, or is unreadable
`

const helpText = `fx-repro reduces a FiveM (FXServer) crash to a minimal shareable repro.

You confirm each trial. fx-repro does not detect client crashes.

Usage:
  fx-repro <command> [arguments]

Commands:
  scan     Read resources and their manifests
  plan     Propose the next reduced configuration
  record   Record a trial as crash, works, or unknown
  status   Show the resumable trial history
  export   Write a minimal shareable repro

Run "fx-repro scan --help" for scan's flags and output.

` + exitCodesText + `
Status: scan works. plan, record, status, and export are not implemented yet.
`

// commands are the planned workflow verbs, in workflow order.
var commands = []string{"scan", "plan", "record", "status", "export"}

// stubs are the commands that only print NotImplemented.
var stubs = []string{"plan", "record", "status", "export"}

// Run executes one invocation. It returns the process exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || isHelp(args[0]) || args[0] == "help" {
		if len(args) == 2 && args[0] == "help" && args[1] == "scan" {
			fmt.Fprint(stdout, scanHelpText)
			return ExitOK
		}
		fmt.Fprint(stdout, helpText)
		return ExitOK
	}

	name := args[0]
	if name == "scan" {
		return runScan(args[1:], stdout, stderr)
	}
	for _, command := range stubs {
		if command == name {
			fmt.Fprintln(stdout, NotImplemented)
			return ExitNotImplemented
		}
	}

	fmt.Fprintf(stderr, "unknown command %q\n\n%s", name, helpText)
	return ExitUsage
}

func isHelp(arg string) bool { return arg == "-h" || arg == "--help" || arg == "-help" }
