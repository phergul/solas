package main

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/spf13/cobra"

	"github.com/phergul/solas/internal/app"
	"github.com/phergul/solas/internal/apply"
	"github.com/phergul/solas/internal/catalog"
	"github.com/phergul/solas/internal/config"
	"github.com/phergul/solas/internal/inspect"
	"github.com/phergul/solas/internal/planner"
	"github.com/phergul/solas/internal/steam"
)

const previewLong = `Show the computed mod DLL proxy chain, INI patches, Wine overrides,
environment variables, and launch command for a Steam game without making
any changes.`

const previewExample = `solas preview 1091500
solas preview 1091500 --json`

type previewOutput struct {
	AppID      string               `json:"app_id"`
	Game       *steam.Game          `json:"game,omitempty"`
	Analysis   *inspect.Analysis    `json:"analysis,omitempty"`
	RenoDX     *catalog.RenoDXMatch `json:"renodx,omitempty"`
	Luma       *catalog.LumaMatch   `json:"luma,omitempty"`
	Configured bool                 `json:"configured"`
	Applied    bool                 `json:"applied"`
	Drift      *apply.DriftReport   `json:"drift,omitempty"`
	Config     config.GameConfig    `json:"config"`
	Plan       planner.Plan         `json:"plan"`
	Command    string               `json:"command_preview"`
	DLLChain   string               `json:"dll_chain_summary"`
}

func newPreviewCmd(opts *cliOptions) *cobra.Command {
	var (
		asJSON    bool
		steamRoot string
		configDir string
		backupDir string
	)

	cmd := &cobra.Command{
		Use:               "preview <appid>",
		GroupID:           groupGame,
		Short:             "Preview planned DLL chain, env, and command",
		Long:              previewLong,
		Example:           previewExample,
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeAppID,
		RunE: func(cmd *cobra.Command, args []string) error {
			appID, err := parseAppIDArg(args[0])
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			errOut := cmd.ErrOrStderr()
			errStyle := opts.style(errOut)

			defer initCLILogging()()

			store, err := openConfigStore(configDir)
			if err != nil {
				return runtimeErr("%v", err)
			}

			cfg, configured, err := store.Load(appID)
			if err != nil {
				return runtimeErr("%v", err)
			}

			ctx, stop := cliContext()
			defer stop()

			var (
				foundGame   *steam.Game
				analysis    inspect.Analysis
				renodxMatch *catalog.RenoDXMatch
				lumaMatch   *catalog.LumaMatch
			)
			if g, a, findErr := app.FindInstalledGame(steamRoot, appID); findErr == nil {
				foundGame = &g
				if cfg.TargetExe != "" {
					a, _ = a.ResolveTarget(cfg.TargetExe)
				}
				analysis = a
			} else if !errors.Is(findErr, app.ErrGameNotFound) && !asJSON {
				printWarning(errOut, cmd.CommandPath(), errStyle, "failed to inspect installed game %s: %v", appID, findErr)
			}

			if foundGame == nil && !configured {
				return runtimeErr("app %s not found in Steam libraries and has no saved config", appID)
			}

			var plan planner.Plan
			if foundGame != nil {
				prepared := app.PrepareGamePlan(ctx, cfg, *foundGame, analysis, nil, nil, true)
				cfg = prepared.Config
				plan = prepared.Plan
				renodxMatch = prepared.RenoDX
				lumaMatch = prepared.Luma
			} else {
				plan = planner.Build(cfg, analysis)
			}

			var modState apply.State
			if mgr, mgrErr := app.OpenBackupManager(backupDir); mgrErr != nil {
				slog.Warn("failed to open backup manager during preview", "app_id", appID, "err", mgrErr)
				if !asJSON {
					printWarning(errOut, cmd.CommandPath(), errStyle, "failed to open backup manager: %v", mgrErr)
				}
			} else if st, stErr := mgr.Status(appID); stErr == nil {
				modState = st
			} else {
				slog.Warn("failed to check mod status during preview", "app_id", appID, "err", stErr)
				if !asJSON {
					printWarning(errOut, cmd.CommandPath(), errStyle, "failed to check mod status for %s: %v", appID, stErr)
				}
			}

			if asJSON {
				payload := previewOutput{
					AppID:      appID,
					Game:       foundGame,
					RenoDX:     renodxMatch,
					Luma:       lumaMatch,
					Configured: configured,
					Applied:    modState.Applied,
					Drift:      modState.Drift,
					Config:     cfg,
					Plan:       plan,
					Command:    plan.CommandPreview(),
					DLLChain:   plan.DLLChainSummary(),
				}
				if foundGame != nil {
					a := analysis
					payload.Analysis = &a
				}
				return emitJSON(out, payload)
			}

			printPreview(out, appID, foundGame, analysis, cfg, renodxMatch, lumaMatch, configured, modState, plan, opts.style(out))
			return nil
		},
	}

	addJSONFlag(cmd, &asJSON, "output plan preview as JSON")
	addSteamRootFlag(cmd, &steamRoot)
	addConfigDirFlag(cmd, &configDir)
	addBackupDirFlag(cmd, &backupDir)

	return cmd
}

func printPreview(w io.Writer, appID string, game *steam.Game, analysis inspect.Analysis, cfg config.GameConfig, renodxMatch *catalog.RenoDXMatch, lumaMatch *catalog.LumaMatch, configured bool, modState apply.State, plan planner.Plan, st cliStyle) {
	var pairs []kvPair

	if game != nil {
		pairs = append(pairs, kvPair{"Game", formatGameLabel(game.Name, appID, st)})
		if analysis.PrimaryRelExe != "" {
			exeLabel := analysis.PrimaryRelExe
			if cfg.TargetExe != "" {
				if _, ok := analysis.ResolveTarget(cfg.TargetExe); ok {
					exeLabel += " " + st.dim("(manual override)")
				} else {
					exeLabel += " " + st.yellow("(fallback)")
				}
			}
			pairs = append(pairs, kvPair{"Executable", exeLabel})
		}
		if analysis.TargetDir != "" {
			pairs = append(pairs, kvPair{"Target Dir", analysis.TargetDir})
		}
		if len(analysis.GraphicsAPIs) > 0 {
			pairs = append(pairs, kvPair{"Graphics APIs", fmt.Sprintf("%s (%s)", joinStringTypes(analysis.GraphicsAPIs, ",", "-"), analysis.Arch)})
		}
		if renodxMatch != nil {
			label := renodxMatch.AddonName
			if renodxMatch.Generic {
				label = fmt.Sprintf("%s (generic %s fallback)", label, renodxMatch.EngineLabel())
			} else if renodxMatch.Status != "" {
				label = fmt.Sprintf("%s (%s)", label, renodxMatch.Status)
			}
			pairs = append(pairs, kvPair{"RenoDX Match", label})
		} else {
			pairs = append(pairs, kvPair{"RenoDX Match", st.dim("None")})
		}
		if lumaMatch != nil {
			label := lumaMatch.AssetName
			if lumaMatch.Generic {
				label = fmt.Sprintf("%s (generic %s fallback)", label, lumaMatch.EngineLabel())
			}
			pairs = append(pairs, kvPair{"Luma Match", label})
		}
		hookStatus := st.dim("Not hooked")
		if steam.IsHooked(game.LaunchOptions) {
			hookStatus = st.green("Hooked") + " " + st.dim("("+game.LaunchOptions+")")
		} else if strings.TrimSpace(game.LaunchOptions) != "" {
			hookStatus = st.dim("Not hooked (current: " + game.LaunchOptions + ")")
		}
		pairs = append(pairs, kvPair{"Steam Hook", hookStatus})
	} else {
		pairs = append(pairs, kvPair{"Game", fmt.Sprintf("AppID %s %s", appID, st.dim("(not installed locally)"))})
	}

	if configured {
		pairs = append(pairs, kvPair{"Config State", st.green("Saved")})
	} else {
		pairs = append(pairs, kvPair{"Config State", st.dim("Default (unconfigured)")})
	}

	switch {
	case !modState.Applied:
		pairs = append(pairs, kvPair{"Mod State", st.dim("Not applied")})
	case modState.IsDrifted():
		pairs = append(pairs, kvPair{"Mod State", st.yellow("Drifted") + " " + st.dim("("+modState.Drift.Summary()+")")})
	default:
		pairs = append(pairs, kvPair{"Mod State", st.green("Applied")})
	}

	dllChain := plan.DLLChainSummary()
	if dllChain == "None" {
		dllChain = st.dim(dllChain)
	}
	pairs = append(pairs, kvPair{"DLL Chain", dllChain})

	if plan.WineDLLOverrides != "" {
		pairs = append(pairs, kvPair{"WINEDLLOVERRIDES", plan.WineDLLOverrides})
	} else {
		pairs = append(pairs, kvPair{"WINEDLLOVERRIDES", st.dim("None")})
	}

	if len(plan.INIEdits) > 0 {
		edits := make([]string, len(plan.INIEdits))
		for i, e := range plan.INIEdits {
			edits[i] = e.File + " (" + e.Summary + ")"
		}
		pairs = append(pairs, kvPair{"Planned INI", strings.Join(edits, "; ")})
	}

	pairs = append(pairs, kvPair{"Command Preview", plan.CommandPreview()})
	writeKV(w, pairs, st)

	if keys := plan.EnvKeys(); len(keys) > 0 {
		fmt.Fprintf(w, "\n%s\n", st.heading("Environment:"))
		for _, k := range keys {
			fmt.Fprintf(w, "  %s=%s\n", st.accent(k), plan.Env[k])
		}
	}

	if len(plan.Warnings) > 0 || modState.IsDrifted() {
		fmt.Fprintf(w, "\n%s\n", st.heading("Warnings:"))
		for _, warn := range plan.Warnings {
			fmt.Fprintf(w, "  %s %s\n", formatSeverityTag(string(warn.Severity), st), warn.Message)
		}
		if modState.IsDrifted() {
			if modState.Drift.TargetDirMissing {
				fmt.Fprintf(w, "  %s Applied mod target directory is missing; run 'solas restore %s' to clear stale backups.\n", st.yellow("[WARN]"), appID)
			} else {
				fmt.Fprintf(w, "  %s Applied mod files drifted (%s); run 'solas apply %s' to re-apply.\n", st.yellow("[WARN]"), modState.Drift.Summary(), appID)
			}
		}
	}
}
