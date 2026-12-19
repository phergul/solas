package main

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

func renderHelp(cmd *cobra.Command, w io.Writer, st cliStyle) {
	cmd.InitDefaultHelpFlag()

	var b strings.Builder

	desc := strings.TrimSpace(cmd.Long)
	if desc == "" {
		desc = strings.TrimSpace(cmd.Short)
	}
	if desc != "" {
		b.WriteString(desc)
		b.WriteString("\n\n")
	}

	b.WriteString(st.heading("Usage:"))
	b.WriteByte('\n')
	b.WriteString("  ")
	b.WriteString(usageLine(cmd))
	b.WriteByte('\n')

	writeCommandSections(&b, cmd, st)

	if localFlags := collectVisibleFlags(cmd.NonInheritedFlags()); len(localFlags) > 0 {
		b.WriteByte('\n')
		b.WriteString(st.heading("Options:"))
		b.WriteByte('\n')
		writeFlagList(&b, localFlags, st)
	}

	if globalFlags := collectVisibleFlags(cmd.InheritedFlags()); len(globalFlags) > 0 {
		b.WriteByte('\n')
		b.WriteString(st.heading("Global options:"))
		b.WriteByte('\n')
		writeFlagList(&b, globalFlags, st)
	}

	if ex := strings.TrimSpace(cmd.Example); ex != "" {
		b.WriteByte('\n')
		b.WriteString(st.heading("Examples:"))
		b.WriteByte('\n')
		for line := range strings.SplitSeq(ex, "\n") {
			if strings.TrimSpace(line) == "" {
				b.WriteByte('\n')
				continue
			}
			b.WriteString("  ")
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}

	_, _ = io.WriteString(w, b.String())
}

func usageLine(cmd *cobra.Command) string {
	if cmd.HasAvailableSubCommands() && !strings.Contains(cmd.Use, "[") && !strings.Contains(cmd.Use, "<") {
		return cmd.CommandPath() + " [command] [flags]"
	}
	if cmd.DisableFlagParsing {
		if cmd.HasParent() {
			return cmd.Parent().CommandPath() + " " + cmd.Use
		}
		return cmd.Use
	}
	line := cmd.UseLine()
	if cmd.HasAvailableFlags() && !strings.Contains(line, "[flags]") {
		line += " [flags]"
	}
	return line
}

func writeCommandSections(b *strings.Builder, cmd *cobra.Command, st cliStyle) {
	subs := availableSubcommands(cmd)
	if len(subs) == 0 {
		return
	}

	groups := cmd.Groups()
	if len(groups) == 0 {
		b.WriteByte('\n')
		b.WriteString(st.heading("Commands:"))
		b.WriteByte('\n')
		writeSubcommandRows(b, subs, st)
		return
	}

	grouped := make(map[string][]*cobra.Command, len(groups))
	var ungrouped []*cobra.Command
	for _, sub := range subs {
		if sub.GroupID != "" {
			grouped[sub.GroupID] = append(grouped[sub.GroupID], sub)
		} else {
			ungrouped = append(ungrouped, sub)
		}
	}

	for _, g := range groups {
		list := grouped[g.ID]
		if len(list) == 0 {
			continue
		}
		b.WriteByte('\n')
		title := strings.TrimRight(g.Title, ":") + ":"
		b.WriteString(st.heading(title))
		b.WriteByte('\n')
		writeSubcommandRows(b, list, st)
	}

	if len(ungrouped) > 0 {
		b.WriteByte('\n')
		b.WriteString(st.heading("Other:"))
		b.WriteByte('\n')
		writeSubcommandRows(b, ungrouped, st)
	}
}

func availableSubcommands(cmd *cobra.Command) []*cobra.Command {
	var out []*cobra.Command
	for _, sub := range cmd.Commands() {
		if sub.Hidden {
			continue
		}
		if sub.IsAvailableCommand() || sub.Name() == "help" {
			out = append(out, sub)
		}
	}
	return out
}

func writeSubcommandRows(b *strings.Builder, cmds []*cobra.Command, st cliStyle) {
	labels := make([]string, len(cmds))
	maxWidth := 0
	for i, sub := range cmds {
		label := sub.Name()
		if len(sub.Aliases) > 0 {
			label += ", " + strings.Join(sub.Aliases, ", ")
		}
		labels[i] = label
		if n := utf8.RuneCountInString(label); n > maxWidth {
			maxWidth = n
		}
	}

	for i, sub := range cmds {
		pad := maxWidth - utf8.RuneCountInString(labels[i]) + 2
		b.WriteString("  ")
		b.WriteString(st.accent(labels[i]))
		if sub.Short != "" {
			b.WriteString(strings.Repeat(" ", pad))
			b.WriteString(sub.Short)
		}
		b.WriteByte('\n')
	}
}

func collectVisibleFlags(fs *pflag.FlagSet) []*pflag.Flag {
	if fs == nil {
		return nil
	}
	var out []*pflag.Flag
	fs.VisitAll(func(f *pflag.Flag) {
		if f.Hidden {
			return
		}
		out = append(out, f)
	})
	return out
}

func writeFlagList(b *strings.Builder, flags []*pflag.Flag, st cliStyle) {
	hasShort := slices.ContainsFunc(flags, func(f *pflag.Flag) bool {
		return f.Shorthand != ""
	})

	specs := make([]string, len(flags))
	descs := make([]string, len(flags))
	maxSpec := 0

	for i, f := range flags {
		placeholder, usage := flagPlaceholderAndUsage(f)

		var spec strings.Builder
		spec.WriteString("  ")
		if f.Shorthand != "" {
			spec.WriteByte('-')
			spec.WriteString(f.Shorthand)
			spec.WriteString(", --")
		} else if hasShort {
			spec.WriteString("    --")
		} else {
			spec.WriteString("--")
		}
		spec.WriteString(f.Name)
		if placeholder != "" {
			spec.WriteByte(' ')
			spec.WriteString(placeholder)
		}

		specs[i] = spec.String()
		if n := utf8.RuneCountInString(specs[i]); n > maxSpec {
			maxSpec = n
		}

		if shouldShowDefault(f) {
			usage = fmt.Sprintf("%s (default %s)", usage, f.DefValue)
		}
		descs[i] = usage
	}

	for i := range flags {
		b.WriteString(st.accent(specs[i]))
		if descs[i] != "" {
			pad := maxSpec - utf8.RuneCountInString(specs[i]) + 2
			b.WriteString(strings.Repeat(" ", pad))
			b.WriteString(descs[i])
		}
		b.WriteByte('\n')
	}
}

func flagPlaceholderAndUsage(f *pflag.Flag) (placeholder, usage string) {
	name, desc := pflag.UnquoteUsage(f)
	if ann, ok := f.Annotations[flagPlaceholderAnnotation]; ok && len(ann) > 0 {
		return ann[0], desc
	}
	if name == "" {
		return "", desc
	}
	return strings.ToUpper(name), desc
}

func shouldShowDefault(f *pflag.Flag) bool {
	if f.DefValue == "" {
		return false
	}
	switch f.Value.Type() {
	case "bool":
		return f.DefValue == "true"
	case "string":
		return f.DefValue != ""
	case "int", "int64", "uint", "uint64", "count":
		return f.DefValue != "0"
	default:
		return f.DefValue != "[]"
	}
}
