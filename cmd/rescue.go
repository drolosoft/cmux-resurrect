package cmd

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/drolosoft/cmux-resurrect/internal/client"
	"github.com/drolosoft/cmux-resurrect/internal/model"
	"github.com/drolosoft/cmux-resurrect/internal/orchestrate"
	"github.com/drolosoft/cmux-resurrect/internal/persist"
	"github.com/spf13/cobra"
)

var (
	rescueDryRun bool
	rescueYes    bool
)

var rescueCmd = &cobra.Command{
	Use:   "rescue [name]",
	Short: "Bring back what a crash closed",
	Long: `Looks through the autosaves of crex watch for the last time two or more
workspaces disappeared at once, shows the ones that are still missing and
restores only those. Nothing that is open now is closed or changed.

Without a name it uses "autosave", the one crex watch saves by default.`,
	Args: cobra.MaximumNArgs(1),
	RunE: runRescue,
}

func init() {
	rescueCmd.Flags().BoolVar(&rescueDryRun, "dry-run", false, "show what is missing and the commands, without restoring")
	rescueCmd.Flags().BoolVarP(&rescueYes, "yes", "y", false, "restore without asking")
	rescueCmd.ValidArgsFunction = completeLayoutNames
	rootCmd.AddCommand(rescueCmd)
}

// rescueOptions is what the user asked for and where to read and write.
type rescueOptions struct {
	name   string
	dryRun bool
	yes    bool

	// autoAccept and skipPing go to the Restorer as they are.
	autoAccept []string
	skipPing   bool

	// in is where the answer to the question comes from.
	in io.Reader

	// messages gets everything written for a person, and commands only the
	// lines of a dry run, so those can be piped on their own.
	messages io.Writer
	commands io.Writer
}

// runRescue reads the arguments of `crex rescue` and runs it.
func runRescue(cmd *cobra.Command, args []string) error {
	name := orchestrate.AutosaveName
	if len(args) > 0 {
		name = args[0]
	}

	store, err := newStore()
	if err != nil {
		return err
	}

	// External apps that set CREX_BACKEND have already chosen a backend they
	// can reach, as in `crex restore`.
	backend := newClient()
	skipPing := os.Getenv("CREX_BACKEND") != ""
	if !skipPing {
		if err := backend.Ping(); err != nil {
			return fmt.Errorf("backend not reachable: %w", err)
		}
	}

	return rescue(backend, store, rescueOptions{
		name:       name,
		dryRun:     rescueDryRun,
		yes:        rescueYes,
		autoAccept: cfg.AutoAccept,
		skipPing:   skipPing,
		in:         os.Stdin,
		messages:   os.Stderr,
		commands:   os.Stdout,
	})
}

// rescue finds the workspaces a crash closed, shows them and restores them
// once the user agrees.
func rescue(backend client.Backend, store persist.Store, options rescueOptions) error {
	o := newWF(options.messages)

	crash, err := orchestrate.FindCrash(backend, store, options.name)
	if errors.Is(err, orchestrate.ErrNoVersions) {
		return fmt.Errorf("no autosaves called %q, start them with: crex watch --daemon", options.name)
	}
	if err != nil {
		return err
	}
	if crash == nil {
		o.f("\n%s\n\n", dimStyle.Render(fmt.Sprintf("Nothing to rescue: no two %s of %q disappeared at once.", unitName(2), options.name)))
		return nil
	}

	count := len(crash.Layout.Workspaces)
	o.f("\n%s\n", yellowStyle.Render(fmt.Sprintf("🛟 %d %s disappeared at once", count, unitName(count))))
	o.f("%s%s\n\n", showIndent, dimStyle.Render("Last saved together "+lastSeenText(crash.SeenAt)))
	renderLost(options.messages, crash.Layout)
	o.ln()

	if !options.dryRun && !options.yes {
		o.f("Restore them? What is open now stays open. [y/N] ")
		if !answeredYes(options.in) {
			o.ln("Cancelled.")
			return nil
		}
		o.ln()
	}

	restorer := &orchestrate.Restorer{
		Client:     backend,
		Store:      store,
		AutoAccept: options.autoAccept,
		SkipPing:   options.skipPing,
	}
	newRestoreProgress(options.messages).attach(restorer)

	// The missing ones are known already, so skipping by title would only
	// drop one that happens to be called like something open.
	const skipMatching = false
	result, err := restorer.RestoreLayout(crash.Layout, options.dryRun, orchestrate.RestoreModeAdd, skipMatching)
	if err != nil {
		return err
	}

	if options.dryRun {
		renderDryRun(options.messages, options.commands, result)
		return nil
	}

	renderRestoreResult(options.messages, result)
	return nil
}

// lastSeenText is the local time of a version, with how long ago it was while
// that is less than a week. After that the date says enough.
func lastSeenText(seenAt time.Time) string {
	text := seenAt.Local().Format("Jan 02 15:04")
	if time.Since(seenAt) < 7*24*time.Hour {
		text += " (" + formatAge(seenAt) + ")"
	}

	return text
}

// answeredYes reads one line and reports whether it is a yes. An empty line
// or the end of the input is a no.
func answeredYes(in io.Reader) bool {
	answer, _ := bufio.NewReader(in).ReadString('\n')
	answer = strings.TrimSpace(strings.ToLower(answer))

	return answer == "y" || answer == "yes"
}

// renderLost lists the lost workspaces with their folder, under their group
// headers like `crex show`, one line each because there may be dozens.
func renderLost(w io.Writer, layout *model.Layout) {
	o := newWF(w)
	for _, section := range layout.Sections() {
		indent := showIndent
		if section.Group != nil {
			o.f("%s%s\n", showIndent, showGroupHeader(*section.Group))
			indent += showGroupIndent
		}

		for _, position := range section.Members {
			workspace := layout.Workspaces[position]
			line := workspaceLabel(workspace, section.Group != nil)
			line += "  " + dimStyle.Render(orchestrate.AbbreviateHome(workspace.CWD))
			if panes := savedPaneCount(workspace); panes != "" {
				line += dimStyle.Render(" " + panes)
			}
			o.f("%s%s\n", indent, line)
		}
	}
}
