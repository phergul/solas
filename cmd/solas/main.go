package main

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/phergul/solas/internal/config"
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
	if handled, code := tryRunFastPath(args, os.Stderr, runner.Run); handled {
		return code
	}

	return executeCLI(args, os.Stdout, os.Stderr)
}

func tryRunFastPath(args []string, stderr io.Writer, runFn func([]string) error) (bool, int) {
	inv := parseRunInvocation(args)
	if !inv.isRun {
		return false, 0
	}
	if inv.err != nil {
		errStyle := newStyle(inv.colorMode, stderr)
		printCLIError(stderr, "solas run", inv.err.Error(), true, errStyle)
		return true, 2
	}
	if inv.wantsHelp {
		return false, 0
	}
	if err := runFn(inv.runArgs); err != nil {
		errStyle := newStyle(inv.colorMode, stderr)
		if errors.Is(err, runner.ErrUsage) {
			printCLIError(stderr, "solas run", formatRunUsageError(err), true, errStyle)
			return true, 2
		}
		if errors.Is(err, config.ErrInvalidAppID) {
			printCLIError(stderr, "solas run", err.Error(), true, errStyle)
			return true, 2
		}
		printCLIError(stderr, "solas run", err.Error(), false, errStyle)
		return true, 1
	}
	return true, 0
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
