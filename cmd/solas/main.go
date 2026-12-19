package main

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/phergul/solas/internal/runner"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		return launchGUI()
	}

	// Fast-path `solas run` before Cobra initialization to preserve <2ms Steam launch overhead
	// and avoid pflag parsing game arguments after `--`.
	if args[0] == "run" && !wantsRunHelp(args[1:]) {
		if err := runner.Run(args[1:]); err != nil {
			errStyle := newStyle("auto", os.Stderr)
			if errors.Is(err, runner.ErrUsage) {
				printCLIError(os.Stderr, "solas run", err.Error(), true, errStyle)
				return 2
			}
			printCLIError(os.Stderr, "solas run", err.Error(), false, errStyle)
			return 1
		}
		return 0
	}

	return executeCLI(args, os.Stdout, os.Stderr)
}

func executeCLI(args []string, stdout, stderr io.Writer) int {
	opts := &cliOptions{colorMode: "auto"}
	root := newRootCmd(opts, stdout, stderr)
	root.SetArgs(args)

	executed, err := root.ExecuteC()
	if err == nil {
		return 0
	}

	cmdPath := root.CommandPath()
	if executed != nil {
		cmdPath = executed.CommandPath()
	}
	errStyle := opts.style(stderr)

	if ce, ok := errors.AsType[*cliError](err); ok {
		printCLIError(stderr, cmdPath, ce.msg, ce.showHint, errStyle)
		return ce.code
	}

	printCLIError(stderr, cmdPath, err.Error(), true, errStyle)
	return 2
}

func printCLIError(w io.Writer, cmdPath, msg string, showHint bool, st cliStyle) {
	fmt.Fprintf(w, "%s %s\n", st.red(cmdPath+":"), msg)
	if showHint {
		fmt.Fprintln(w, st.dim(fmt.Sprintf("Run '%s --help' for usage.", cmdPath)))
	}
}
