package main

import (
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

const flagPlaceholderAnnotation = "solas_placeholder"

func setFlagPlaceholder(fs *pflag.FlagSet, name, placeholder string) {
	if f := fs.Lookup(name); f != nil {
		if f.Annotations == nil {
			f.Annotations = make(map[string][]string)
		}
		f.Annotations[flagPlaceholderAnnotation] = []string{placeholder}
	}
}

func addJSONFlag(cmd *cobra.Command, dst *bool, usage string) {
	cmd.Flags().BoolVarP(dst, "json", "j", false, usage)
}

func addDirFlag(cmd *cobra.Command, dst *string, name, usage string) {
	cmd.Flags().StringVar(dst, name, "", usage)
	setFlagPlaceholder(cmd.Flags(), name, "PATH")
	_ = cmd.MarkFlagDirname(name)
}

func addFileFlag(cmd *cobra.Command, dst *string, name, usage string) {
	cmd.Flags().StringVar(dst, name, "", usage)
	setFlagPlaceholder(cmd.Flags(), name, "PATH")
	_ = cmd.MarkFlagFilename(name)
}

func addSteamRootFlag(cmd *cobra.Command, dst *string) {
	addDirFlag(cmd, dst, "steam-root", "explicit Steam root directory to scan")
}

func addConfigDirFlag(cmd *cobra.Command, dst *string) {
	addDirFlag(cmd, dst, "config-dir", "override Solas config directory")
}

func addBackupDirFlag(cmd *cobra.Command, dst *string) {
	addDirFlag(cmd, dst, "backup-dir", "override Solas backups directory")
}

func addCacheDirFlag(cmd *cobra.Command, dst *string) {
	addDirFlag(cmd, dst, "cache-dir", "override Solas downloads cache directory")
}

func addShadersDirFlag(cmd *cobra.Command, dst *string) {
	addDirFlag(cmd, dst, "shaders-dir", "override shared ReShade shaders directory")
}
