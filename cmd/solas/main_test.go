package main

import (
	"flag"
	"reflect"
	"testing"
)

func TestReorderFlagsFirstWithDoubleDash(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.Bool("json", false, "")
	fs.String("steam-root", "", "")

	args := []string{"1091500", "--json", "--steam-root", "/steam", "--", "--literal-flag", "extra"}
	got := reorderFlagsFirst(args, fs)
	want := []string{"--json", "--steam-root", "/steam", "--", "1091500", "--literal-flag", "extra"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("reorderFlagsFirst = %q, want %q", got, want)
	}
}
