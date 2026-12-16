package tui

import (
	"errors"
	"fmt"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/drolosoft/cmux-resurrect/internal/model"
	"github.com/drolosoft/cmux-resurrect/internal/orchestrate"
)

// execRescue shows the workspaces a crash closed, like `crex rescue`, and
// asks before restoring them.
func (m *ShellModel) execRescue(name string) {
	if m.client == nil {
		m.writeError("No backend connected")
		return
	}

	crash, err := orchestrate.FindCrash(m.client, m.store, name)
	if errors.Is(err, orchestrate.ErrNoVersions) {
		m.writeError(fmt.Sprintf("No autosaves called %q, start them with: crex watch --daemon", name))
		return
	}
	if err != nil {
		m.writeError(err.Error())
		return
	}
	if crash == nil {
		message := fmt.Sprintf("  Nothing to rescue: no two %s of %q disappeared at once.", unitLabel(m.backend, 2), name)
		m.output.WriteString(shellDimStyle.Render(message))
		m.output.WriteString("\n\n")
		return
	}

	count := len(crash.Layout.Workspaces)
	heading := fmt.Sprintf("  🛟 %d %s disappeared at once", count, unitLabel(m.backend, count))
	m.output.WriteString(shellHeadingStyle.Render(heading))
	m.output.WriteString("\n")
	m.output.WriteString(shellDimStyle.Render("  Last saved together " + crash.SeenAt.Local().Format("Jan 02 15:04")))
	m.output.WriteString("\n\n")
	m.listLost(crash.Layout)
	m.output.WriteString("\n")

	m.confirmMsg = shellHeadingStyle.Render("  Restore them? What is open now stays open. [y/N]")
	m.confirmFn = func() tea.Cmd {
		return m.startRescue(crash.Layout)
	}
	m.mode = modeConfirm
}

// listLost writes the lost workspaces with their folder, one line each, under
// the same group headers as the show command.
func (m *ShellModel) listLost(layout *model.Layout) {
	for _, section := range layout.Sections() {
		indent := "  "
		if section.Group != nil {
			fmt.Fprintf(m.output, "  %s\n", groupHeader(*section.Group))
			indent += groupIndent
		}

		for _, position := range section.Members {
			workspace := layout.Workspaces[position]
			title := shellSuccessStyle.Render(workspace.Title)
			if section.IsAnchor(position) && model.AnchorShownAsGroup(workspace.Title, workspace.Group) {
				title = shellDimStyle.Render("(anchor)")
			} else if section.IsAnchor(position) {
				title += anchorTag()
			}

			folder := shellDimStyle.Render(orchestrate.AbbreviateHome(workspace.CWD))
			fmt.Fprintf(m.output, "%s%s  %s\n", indent, title, folder)
		}
	}
}

// startRescue restores the lost workspaces in the background. The result
// arrives as the same message a restore sends.
func (m *ShellModel) startRescue(layout *model.Layout) tea.Cmd {
	m.output.WriteString(shellDimStyle.Render("  Restoring…"))
	m.output.WriteString("\n")

	restorer := &orchestrate.Restorer{
		Client:     m.client,
		Store:      m.store,
		AutoAccept: m.autoAccept,
	}

	return func() tea.Msg {
		result, err := restorer.RestoreLayout(layout, false, orchestrate.RestoreModeAdd, false)
		return restoreResultMsg{result: result, err: err}
	}
}
