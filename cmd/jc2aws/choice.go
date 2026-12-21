package main

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// ---------------------------------------------------------------------------
// choiceModel generic choice selector (confirm, done menu, ...)
// ---------------------------------------------------------------------------

type choiceModel struct {
	title   string
	cursor  int
	choices []string
	chosen  int // -1 until chosen
}

func newChoiceModel(title string, choices []string) choiceModel {
	return choiceModel{
		title:   title,
		choices: choices,
		chosen:  -1,
	}
}

func (m choiceModel) Update(msg tea.Msg) (choiceModel, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "up":
			if m.cursor > 0 {
				m.cursor--
			}
		case "down":
			if m.cursor < len(m.choices)-1 {
				m.cursor++
			}
		case "enter":
			m.chosen = m.cursor
		}
	}

	return m, nil
}

func (m choiceModel) View() string {
	var b strings.Builder

	b.WriteString(promptLabelStyle.Render(m.title) + "\n\n")

	for i, c := range m.choices {
		if i == m.cursor {
			b.WriteString(cursorStyle.Render("> ") + selectedItemStyle.Render(c) + "\n")
		} else {
			b.WriteString("  " + normalItemStyle.Render(c) + "\n")
		}
	}

	b.WriteString("\n" + hintStyle.Render("\u2191/\u2193 navigate  enter select  esc reset") + "\n")

	return b.String()
}

// ChosenIndex returns the index of the chosen item, or -1 if nothing chosen yet.
func (m choiceModel) ChosenIndex() int {
	return m.chosen
}

// IsChosen returns true if the user has made a selection.
func (m choiceModel) IsChosen() bool {
	return m.chosen >= 0
}
