// Package cli parses argv for the fx-repro commands: scan, plan, record,
// status, and export.
package cli

import (
	"fmt"
	"io"
)

// Exit codes. They are part of the documented interface (README, help).
const (
	ExitOK     = 0 // success, or help was printed
	ExitUsage  = 2 // unknown command or flag, wrong arguments
	ExitIssues = 3 // scan or plan finished and found missing dependencies or cycles
	ExitIO     = 4 // the resources directory, state file, or an export file cannot be read or written, the state file is invalid, or a command refused
)

const exitCodesText = `Exit codes:
  0  success, or help (scan, plan: no missing dependencies or cycles;
     warnings may be listed)
  2  usage error: unknown command or flag, wrong number of arguments,
     --pin of a resource that was not found, a verdict that is not
     crash, works, or unknown, or two export outputs on stdout
  3  scan or plan finished and found missing dependencies or dependency cycles
     (plan still prints its trial and writes the state file)
  4  the resources directory does not exist, is not a directory, or is
     unreadable; the state file is missing, cannot be read or written, is
     invalid, or is for another resources directory; record refused (the
     search is done, the trial already has a verdict, or the resources
     changed); or export refused a file named server.cfg or could not
     write a file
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
  export   Write the trial as a cfg snippet and a shareable repro report

Run "fx-repro help <command>" for its flags and output.

` + exitCodesText

// commands are the workflow verbs, in workflow order.
var commands = []string{"scan", "plan", "record", "status", "export"}

var commandHelp = map[string]string{
	"scan":   scanHelpText,
	"plan":   planHelpText,
	"record": recordHelpText,
	"status": statusHelpText,
	"export": exportHelpText,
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
		return runExport(args[1:], stdout, stderr)
	}

	fmt.Fprintf(stderr, "unknown command %q\n\n%s", args[0], helpText)
	return ExitUsage
}

func isHelp(arg string) bool { return arg == "-h" || arg == "--help" || arg == "-help" }
