package cmd

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/charmbracelet/x/term"
	"github.com/drolosoft/cmux-resurrect/internal/orchestrate"
	"github.com/spf13/cobra"
)

// readKey reads a single keypress in raw terminal mode.
func readKey() (byte, error) {
	state, err := term.MakeRaw(os.Stdin.Fd())
	if err != nil {
		return 0, fmt.Errorf("read key: cannot enter raw mode (is stdin a terminal?): %w", err)
	}
	buf := make([]byte, 3)
	n, _ := os.Stdin.Read(buf)
	_ = term.Restore(os.Stdin.Fd(), state)
	if n == 0 {
		return 0, fmt.Errorf("cancelled")
	}
	return buf[0], nil
}

var restoreDryRun bool
var restoreMode string

var restoreCmd = &cobra.Command{
	Use:   "restore [name] [workspace]",
	Short: "Restore a saved layout",
	Long:  "Recreates tabs, pane arrangements, and sends commands from a saved layout.\n\nYou will be asked whether to replace your current tabs or add to them.\nUse --mode to skip the interactive prompt (useful for scripts).\n\nIf no layout name is given, an interactive picker is shown.",
	Args:  cobra.MaximumNArgs(2),
	RunE:  runRestore,
}

func init() {
	restoreCmd.Flags().BoolVar(&restoreDryRun, "dry-run", false, "show commands without executing")
	restoreCmd.Flags().StringVar(&restoreMode, "mode", "", "restore mode: \"replace\" or \"add\" (skip interactive prompt)")
	restoreCmd.ValidArgsFunction = func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		switch len(args) {
		case 0:
			return completeLayoutNames(cmd, args, toComplete)
		case 1:
			return completeWorkspaceNames(cmd, args, toComplete)
		default:
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
	}
	_ = restoreCmd.RegisterFlagCompletionFunc("mode", func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		return []string{
			"replace\tClose existing " + unitName(2) + " first",
			"add\tKeep existing " + unitName(2),
		}, cobra.ShellCompDirectiveNoFileComp
	})
	rootCmd.AddCommand(restoreCmd)
}

func runRestore(cmd *cobra.Command, args []string) error {
	var name string
	var workspaceFilter string
	var pickerMode orchestrate.RestoreMode
	var pickerModeSet bool
	switch len(args) {
	case 2:
		name = args[0]
		workspaceFilter = args[1]
	case 1:
		name = args[0]
	default:
		store, err := newStore()
		if err != nil {
			return err
		}
		metas, err := store.List()
		if err != nil {
			return err
		}
		if len(metas) == 0 {
			fmt.Fprintln(os.Stderr, dimStyle.Render("  No saved layouts. Use 'crex save <name>' to create one."))
			return nil
		}
		// Skip the mode step inside the picker if it's already determined.
		skipMode := restoreMode != "" || restoreDryRun || cfg.RestoreMode != ""
		pick, err := pickLayout(metas, skipMode)
		if err != nil {
			return err
		}
		name = pick.Layout
		workspaceFilter = pick.Workspace
		if !skipMode {
			pickerMode = pick.Mode
			pickerModeSet = true
		}
	}

	// Validate --mode flag value early.
	if restoreMode != "" && restoreMode != "replace" && restoreMode != "add" {
		return fmt.Errorf("invalid --mode %q: must be \"replace\" or \"add\"", restoreMode)
	}

	cl := newClient()
	store, err := newStore()
	if err != nil {
		return err
	}

	// Fail fast BEFORE any interactive prompt: asking replace-vs-add and
	// only then discovering the backend is unreachable wastes the user's
	// answers (a dead leaked-env backend used to die exactly there).
	if !restoreDryRun && os.Getenv("CREX_BACKEND") == "" {
		if err := cl.Ping(); err != nil {
			return fmt.Errorf("backend not reachable: %w", err)
		}
	}

	restorer := &orchestrate.Restorer{
		Client:     cl,
		Store:      store,
		AutoAccept: cfg.AutoAccept,
		SkipPing:   os.Getenv("CREX_BACKEND") != "",
	}

	// Each workspace is listed under its group header, like `crex show`.
	newRestoreProgress(os.Stderr).attach(restorer)

	// Determine restore mode.
	var mode orchestrate.RestoreMode
	skipMatching := true // default: keep matching tabs
	switch {
	case restoreMode == "replace":
		mode = orchestrate.RestoreModeReplace
	case restoreMode == "add":
		mode = orchestrate.RestoreModeAdd
	case restoreDryRun:
		mode = orchestrate.RestoreModeAdd
	case pickerModeSet:
		mode = pickerMode
	default:
		switch cfg.RestoreMode {
		case "replace":
			mode = orchestrate.RestoreModeReplace
		case "add":
			mode = orchestrate.RestoreModeAdd
		default:
			if workspaceFilter != "" {
				mode = orchestrate.RestoreModeAdd
			} else {
				layout, loadErr := store.Load(name)
				if loadErr != nil {
					return loadErr
				}
				titles := make([]string, len(layout.Workspaces))
				for i, ws := range layout.Workspaces {
					titles[i] = ws.Title
				}
				detection := orchestrate.DetectRestoreState(cl, titles)

				switch detection.Hint {
				case orchestrate.HintNoop:
					fmt.Fprintln(os.Stderr)
					fmt.Fprintln(os.Stderr, dimStyle.Render("Layout already matches current tabs. Nothing to do."))
					return nil
				case orchestrate.HintAutoAdd:
					mode = orchestrate.RestoreModeAdd
				case orchestrate.HintAskFresh:
					// Matching tabs exist but no extras — Replace/Add are equivalent
					// for closing. Just ask Skip/Fresh directly.
					mode = orchestrate.RestoreModeAdd
					skip, err := promptSkipMatching()
					if err != nil {
						fmt.Fprintln(os.Stderr, "\n"+dimStyle.Render("Cancelled."))
						return nil
					}
					skipMatching = skip
				case orchestrate.HintAskMode:
					prompted, err := promptRestoreMode()
					if err != nil {
						fmt.Fprintln(os.Stderr, "\n"+dimStyle.Render("Cancelled."))
						return nil
					}
					mode = prompted
					skipMatching = false
				case orchestrate.HintAskBoth:
					prompted, err := promptRestoreMode()
					if err != nil {
						fmt.Fprintln(os.Stderr, "\n"+dimStyle.Render("Cancelled."))
						return nil
					}
					mode = prompted
					if mode == orchestrate.RestoreModeReplace {
						skip, err := promptSkipMatching()
						if err != nil {
							fmt.Fprintln(os.Stderr, "\n"+dimStyle.Render("Cancelled."))
							return nil
						}
						skipMatching = skip
					}
				}
			}
		}
	}

	if restoreDryRun {
		fmt.Fprintln(os.Stderr)
		fmt.Fprintf(os.Stderr, "%s %s\n", yellowStyle.Render("👁️  Dry-run restore of"), greenStyle.Render(name))
	} else {
		action := "🔄 Syncing (replace)"
		if mode == orchestrate.RestoreModeAdd {
			action = "➕ Syncing (add)"
		}
		fmt.Fprintln(os.Stderr)
		fmt.Fprintf(os.Stderr, "%s %s\n", yellowStyle.Render(action), greenStyle.Render(name))
	}

	result, err := restorer.Restore(name, restoreDryRun, mode, workspaceFilter, skipMatching)
	if err != nil {
		return err
	}

	if restoreDryRun {
		renderDryRun(os.Stderr, os.Stdout, result)
		return nil
	}

	renderRestoreResult(os.Stderr, result)
	return nil
}

// renderDryRun prints the commands a restore would run, with the total after
// them. The commands go to their own writer so they can be piped without the
// messages around them.
func renderDryRun(messages, commands io.Writer, result *orchestrate.RestoreResult) {
	message := newWF(messages)
	command := newWF(commands)

	message.ln()
	for _, line := range result.Commands {
		switch {
		case line == "":
			command.ln()
		case strings.HasPrefix(line, "#"):
			command.ln("  " + yellowStyle.Render(line))
		default:
			// Dim the program name so the action stands out.
			parts := strings.SplitN(line, " ", 3)
			if len(parts) < 2 {
				command.ln("  " + line)
				continue
			}
			command.f("  %s %s", dimStyle.Render(parts[0]), cyanStyle.Render(parts[1]))
			if len(parts) == 3 {
				command.f(" %s", dimStyle.Render(parts[2]))
			}
			command.ln()
		}
	}

	commandCount := len(result.Commands) - countBlanks(result.Commands)
	message.ln()
	message.f("  %s\n\n",
		greenStyle.Render(fmt.Sprintf("✅ %d commands for %d %s", commandCount, result.WorkspacesTotal, unitName(result.WorkspacesTotal))))
}

// renderRestoreResult prints how a restore ended: the totals, then its errors
// and its warnings.
func renderRestoreResult(w io.Writer, result *orchestrate.RestoreResult) {
	o := newWF(w)

	o.ln()
	if result.WorkspacesClosed > 0 {
		o.f("  %s\n", dimStyle.Render(fmt.Sprintf("Closed %d existing %s", result.WorkspacesClosed, unitName(result.WorkspacesClosed))))
	}
	o.f("  %s\n\n",
		greenStyle.Render(fmt.Sprintf("✅ Restored %d/%d %s", result.WorkspacesOK, result.WorkspacesTotal, unitName(result.WorkspacesTotal))))

	if len(result.Errors) > 0 {
		o.f("%s\n", yellowStyle.Render("⚠️  Errors:"))
		for _, restoreError := range result.Errors {
			o.f("  %s\n", dimStyle.Render("• "+restoreError))
		}
		o.ln()
	}
	renderRestoreWarnings(w, result.Warnings)
}

func promptRestoreMode() (orchestrate.RestoreMode, error) {
	fmt.Fprintln(os.Stderr)
	fmt.Fprintf(os.Stderr, "How do you want to restore?\n\n")
	fmt.Fprintf(os.Stderr, "  %s  Close non-matching %s, keep matching\n", cyanStyle.Render("[r]eplace"), unitName(2))
	fmt.Fprintf(os.Stderr, "  %s  Keep all existing %s, add missing\n\n", cyanStyle.Render("[a]dd"), unitName(2))
	fmt.Fprintf(os.Stderr, "Choice [r/a]: ")

	for {
		key, err := readKey()
		if err != nil {
			return 0, err
		}
		switch key {
		case 'r', 'R':
			fmt.Fprintln(os.Stderr)
			return orchestrate.RestoreModeReplace, nil
		case 'a', 'A':
			fmt.Fprintln(os.Stderr)
			return orchestrate.RestoreModeAdd, nil
		case 0x1b, 'q', 'Q', 0x03:
			fmt.Fprintln(os.Stderr)
			return 0, fmt.Errorf("cancelled")
		}
	}
}

func promptSkipMatching() (bool, error) {
	fmt.Fprintf(os.Stderr, "\nTabs already open match the layout.\n\n")
	fmt.Fprintf(os.Stderr, "  %s  Leave matching tabs as they are\n", cyanStyle.Render("[s]kip"))
	fmt.Fprintf(os.Stderr, "  %s  Close and recreate from layout\n\n", cyanStyle.Render("[f]resh"))
	fmt.Fprintf(os.Stderr, "Choice [s/f]: ")

	for {
		key, err := readKey()
		if err != nil {
			return true, err
		}
		switch key {
		case 's', 'S':
			fmt.Fprintln(os.Stderr)
			return true, nil
		case 'f', 'F':
			fmt.Fprintln(os.Stderr)
			return false, nil
		case 0x1b, 'q', 'Q', 0x03:
			fmt.Fprintln(os.Stderr)
			return true, fmt.Errorf("cancelled")
		}
	}
}

func countBlanks(cmds []string) int {
	n := 0
	for _, c := range cmds {
		if c == "" || strings.HasPrefix(c, "#") {
			n++
		}
	}
	return n
}

// renderRestoreWarnings lists what a restore wants the user to know without
// it being an error, such as groups that came back as loose workspaces. Same
// look as the error list, under its own label.
func renderRestoreWarnings(w io.Writer, warnings []string) {
	if len(warnings) == 0 {
		return
	}

	o := newWF(w)
	o.f("%s\n", yellowStyle.Render("⚠️  Warnings:"))
	for _, warning := range warnings {
		o.f("  %s\n", dimStyle.Render("• "+warning))
	}
	o.ln()
}
