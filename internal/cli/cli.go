// Package cli parses argv for the fx-repro commands.
// scan and plan are implemented; record, status, and export are stubs.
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
	ExitIssues         = 3 // scan or plan finished and found missing dependencies or cycles
	ExitIO             = 4 // the resources directory or state file cannot be read or written, or the state file is invalid
)

const exitCodesText = `Exit codes:
  0  success (scan, plan: no missing dependencies or cycles; warnings may be listed)
  1  command not implemented yet (record, status, export)
  2  usage error: unknown command or flag, wrong number of arguments,
     or --pin of a resource that was not found
  3  scan or plan finished and found missing dependencies or dependency cycles
     (plan still prints its trial and writes the state file)
  4  the resources directory does not exist, is not a directory, or is
     unreadable; or the state file cannot be read or written, or is invalid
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

Run "fx-repro scan --help" or "fx-repro plan --help" for flags and output.

` + exitCodesText + `
Status: scan and plan work. record, status, and export are not implemented yet.
`

// commands are the planned workflow verbs, in workflow order.
var commands = []string{"scan", "plan", "record", "status", "export"}

// stubs are the commands that only print NotImplemented.
var stubs = []string{"record", "status", "export"}

// Run executes one invocation. It returns the process exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || isHelp(args[0]) || args[0] == "help" {
		switch {
		case len(args) == 2 && args[0] == "help" && args[1] == "scan":
			fmt.Fprint(stdout, scanHelpText)
		case len(args) == 2 && args[0] == "help" && args[1] == "plan":
			fmt.Fprint(stdout, planHelpText)
		default:
			fmt.Fprint(stdout, helpText)
		}
		return ExitOK
	}

	name := args[0]
	switch name {
	case "scan":
		return runScan(args[1:], stdout, stderr)
	case "plan":
		return runPlan(args[1:], stdout, stderr)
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
