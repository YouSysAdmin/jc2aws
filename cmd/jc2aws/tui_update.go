package main

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/yousysadmin/jc2aws/internal/validators"
	"github.com/yousysadmin/jc2aws/pkg"
	"github.com/yousysadmin/jc2aws/pkg/update"
)

// ---------------------------------------------------------------------------
// Update
// ---------------------------------------------------------------------------

func (m tuiModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		// The early return below keeps the message away from the component
		// delegation block, so the new size has to be pushed explicitly.
		m.resizeComponents()

		return m, nil

	case updateCheckMsg:
		if msg.latestVersion != "" {
			m.updateVersion = msg.latestVersion
			// The banner arrives asynchronously and costs the component rows.
			m.resizeComponents()
		}

		return m, nil

	case tea.KeyPressMsg:
		if msg.String() == "ctrl+c" {
			m.quitting = true

			return m, tea.Quit
		}

		// ESC restarts the wizard from any interactive step (not during fetch).
		if msg.String() == "esc" {
			switch m.compType {
			case compSelect, compInput, compChoice, compAwaitKey:
				nm := m.restart()

				return nm, nm.initCmd()
			}
		}

	case credentialResultMsg:
		if msg.err != nil {
			m.credErr = msg.err
			m.current = stepDone
			m.initStep()

			return m, nil
		}

		m.credResult = new(msg.cred)

		// Write output immediately inside the TUI
		return m, m.writeOutput()

	case outputResultMsg:
		m.outputDone = true
		if msg.err != nil {
			m.outputErr = msg.err
		}

		m.current = stepDone
		m.initStep()
		if m.done {
			return m, tea.Quit
		}

		return m, nil
	}

	// Delegate to active component
	var cmd tea.Cmd

	switch m.compType {
	case compSelect:
		m.selectComp, cmd = m.selectComp.Update(msg)
		if item, ok := m.selectComp.Selected(); ok {
			m.handleSelectResult(item, m.selectComp.chosen)

			return m, m.initCmd()
		}

		return m, cmd

	case compInput:
		m.inputComp, cmd = m.inputComp.Update(msg)
		if m.inputComp.IsSubmitted() {
			m.handleInputResult(m.inputComp.Value())

			return m, m.initCmd()
		}

		return m, cmd

	case compChoice:
		m.choiceComp, cmd = m.choiceComp.Update(msg)
		if m.choiceComp.IsChosen() {
			return m.handleChoiceResult()
		}

		return m, cmd

	case compSpinner:
		m.spinner, cmd = m.spinner.Update(msg)

		return m, cmd

	case compAwaitKey:
		// Any non-esc keypress exits (esc is handled above as restart).
		if _, ok := msg.(tea.KeyPressMsg); ok {
			m.done = true

			return m, tea.Quit
		}

		return m, nil
	}

	return m, nil
}

func (m tuiModel) handleChoiceResult() (tea.Model, tea.Cmd) {
	idx := m.choiceComp.ChosenIndex()

	switch m.current {
	case stepConfirm:
		switch idx {
		case confirmChoiceConfirm:
			m.current = stepFetching
			m.compType = compSpinner

			return m, tea.Batch(m.spinner.Tick, m.fetchCredentials())
		case confirmChoiceRestart:
			nm := m.restart()

			return nm, nm.initCmd()
		}

	case stepDone:
		switch idx {
		case doneChoiceRunAgain:
			nm := m.restart()

			return nm, nm.initCmd()
		case doneChoiceQuit:
			m.done = true

			return m, tea.Quit
		}
	}

	return m, nil
}

// handleSelectResult stores the chosen item. index is its position in the
// unfiltered list, which identifies accounts and roles even when names repeat.
func (m *tuiModel) handleSelectResult(item selectItem, index int) {
	switch m.current {
	case stepAccount:
		accounts := m.appCfg.config.GetAccounts()
		if index < len(accounts) {
			m.account = &accounts[index]
		}

		m.refreshProvider()
		m.setStepValueWithSource(stepAccount, item.name, sourceInteractive)
		m.preResolveSteps()
		m.advanceStep()

	case stepRole:
		if m.account != nil && index < len(m.account.Roles) {
			m.values[stepRole] = m.account.Roles[index].Arn
		}

		m.setStepValueWithSource(stepRole, item.name, sourceInteractive)
		m.advanceStep()

	case stepRegion:
		m.values[stepRegion] = item.name
		m.setStepValueWithSource(stepRegion, item.name, sourceInteractive)
		m.advanceStep()

	case stepOutputFormat:
		m.values[stepOutputFormat] = item.name
		m.setStepValueWithSource(stepOutputFormat, item.name, sourceInteractive)
		m.advanceStep()
	}
}

func (m *tuiModel) handleInputResult(val string) {
	m.values[m.current] = val
	m.setStepValueWithSource(m.current, displayValue(m.current, val), sourceInteractive)
	m.advanceStep()
}

func (m tuiModel) restart() tuiModel {
	nm := newTuiModel(m.appCfg)
	// Preserve terminal dimensions so the layout doesn't shrink to defaults.
	// newTuiModel already ran initStep at the default size, so the component
	// has to be resized after the copy.
	nm.width = m.width
	nm.height = m.height
	// Preserve update check result across restarts. Its banner takes rows from
	// the component, so it has to be set before the resize.
	nm.updateVersion = m.updateVersion
	nm.resizeComponents()

	return nm
}

func (m tuiModel) fetchCredentials() tea.Cmd {
	return func() tea.Msg {
		cred, err := getCredentials(context.Background(), credentialRequest{
			Provider:     m.provider,
			Email:        m.value(stepEmail),
			Password:     m.value(stepPassword),
			IdpURL:       m.value(stepIdpURL),
			MFA:          m.value(stepMFA),
			PrincipalARN: m.value(stepPrincipalARN),
			RoleARN:      m.value(stepRole),
			Region:       m.value(stepRegion),
			Duration:     resolveDuration(m.account),
		})

		return credentialResultMsg{cred: cred, err: err}
	}
}

func (m tuiModel) writeOutput() tea.Cmd {
	cred := m.credResult
	format := m.resolveOutputFormat()
	profileName := m.value(stepCLIProfile)

	return func() tea.Msg {
		switch format {
		case validators.FormatShell:
			// Shell launch happens after TUI exits. Nothing to write now.
			return outputResultMsg{}

		case validators.FormatCLIStdout, validators.FormatEnvStdout:
			// Always defer stdout output to post-TUI (real stdout).
			return outputResultMsg{}

		default:
			// File-based formats (cli, env): write immediately.
			err := outputCredentials(m.provider, *cred, format, profileName)

			return outputResultMsg{err: err}
		}
	}
}

// ---------------------------------------------------------------------------
// Update check
// ---------------------------------------------------------------------------

func checkForUpdate() tea.Cmd {
	return func() tea.Msg {
		result := update.CheckLatestVersion(context.Background(), pkg.Version)
		if result.Err != nil || result.LatestVersion == "" {
			return updateCheckMsg{}
		}

		return updateCheckMsg{latestVersion: result.LatestVersion}
	}
}
