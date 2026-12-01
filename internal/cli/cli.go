// Package cli parses argv for the fx-repro commands.
// scan, plan, record, and status are implemented; export is a stub.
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
	ExitIO             = 4 // the resources directory or state file cannot be read or written, the state file is invalid, or record refused
)

const exitCodesText = `Exit codes:
  0  success, or help (scan, plan: no missing dependencies or cycles;
     warnings may be listed)
  1  command not implemented yet (export)
  2  usage error: unknown command or flag, wrong number of arguments,
     --pin of a resource that was not found, or a verdict that is not
     crash, works, or unknown
  3  scan or plan finished and found missing dependencies or dependency cycles
     (plan still prints its trial and writes the state file)
  4  the resources directory does not exist, is not a directory, or is
     unreadable; the state file is missing, cannot be read or written, is
     invalid, or is for another resources directory; or record refused
     (the search is done, the trial already has a verdict, or the
     resources changed)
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

Run "fx-repro help <command>" for its flags and output.

` + exitCodesText + `
Status: scan, plan, record, and status work. export is not implemented yet.
`

// commands are the planned workflow verbs, in workflow order.
var commands = []string{"scan", "plan", "record", "status", "export"}

var commandHelp = map[string]string{
	"scan":   scanHelpText,
	"plan":   planHelpText,
	"record": recordHelpText,
	"status": statusHelpText,
}

// Run executes one invocation. It returns the process exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || isHelp(args[0]) || args[0] == "help" {
		help := helpText
		if len(args) == 2 && args[0] == "help" && commandHelp[args[1]] != "" {
			help = commandHelp[args[1]]
		}
		fmt.Fprint(stdout, help)
		return ExitOK
	}

	switch args[0] {
	case "scan":
		return runScan(args[1:], stdout, stderr)
	case "plan":
		return runPlan(args[1:], stdout, stderr)
	case "record":
		return runRecord(args[1:], stdout, stderr)
	case "status":
		return runStatus(args[1:], stdout, stderr)
	case "export":
		fmt.Fprintln(stdout, NotImplemented)
		return ExitNotImplemented
	}

	fmt.Fprintf(stderr, "unknown command %q\n\n%s", args[0], helpText)
	return ExitUsage
}

func isHelp(arg string) bool { return arg == "-h" || arg == "--help" || arg == "-help" }
