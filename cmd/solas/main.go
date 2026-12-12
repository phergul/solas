package main

import (
	"fmt"
	"os"

	"github.com/phergul/solas/internal/host"
	"github.com/phergul/solas/internal/ui"
)

var version = "0.1.0-dev"

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		return ui.Run(host.Detect())
	}

	switch args[0] {
	case "-h", "--help", "help":
		printUsage()
		return 0
	case "-v", "--version", "version":
		fmt.Printf("solas %s\n", version)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "solas: unknown command or flag %q\n\n", args[0])
		printUsageTo(os.Stderr)
		return 2
	}
}

func printUsage() {
	printUsageTo(os.Stdout)
}

func printUsageTo(w *os.File) {
	fmt.Fprintf(w, `Linux-native graphics mod and Steam Proton launch manager

Usage:
  solas                 Launch the GTK4 / Libadwaita GUI
  solas help            Show this help message
  solas version         Print version information
`)
}
