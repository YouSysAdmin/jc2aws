package main

import (
	"cmp"
	"fmt"
	"slices"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"github.com/spf13/viper"

	"github.com/yousysadmin/jc2aws/internal/cloud"
	"github.com/yousysadmin/jc2aws/internal/cloud/providers"
	"github.com/yousysadmin/jc2aws/internal/config"
	"github.com/yousysadmin/jc2aws/internal/validators"
)

// ---------------------------------------------------------------------------
// Messages
// ---------------------------------------------------------------------------

type credentialResultMsg struct {
	cred cloud.Credentials
	err  error
}

type outputResultMsg struct {
	err error
}

type updateCheckMsg struct {
	latestVersion string
}

// ---------------------------------------------------------------------------
// Choice indices for the confirm and done menus
// ---------------------------------------------------------------------------

const (
	confirmChoiceConfirm = 0
	confirmChoiceRestart = 1

	doneChoiceRunAgain = 0
	doneChoiceQuit     = 1
)

// compKind identifies the component active for the current step.
type compKind string

const (
	compNone     compKind = ""
	compSelect   compKind = "select"
	compInput    compKind = "input"
	compChoice   compKind = "choice"
	compSpinner  compKind = "spinner"
	compAwaitKey compKind = "await-key"
)

// ---------------------------------------------------------------------------
// Main TUI model
// ---------------------------------------------------------------------------

type tuiModel struct {
	// Application state from CLI flags / config
	appCfg *appConfig

	// Wizard state
	steps   []stepMeta
	current stepID

	// Resolved account (nil until selected)
	account *config.Account

	// Collected values
	values map[stepID]string

	// Active component (only one at a time)
	selectComp selectModel
	inputComp  inputModel
	choiceComp choiceModel
	spinner    spinner.Model

	// Component type active for current step
	compType compKind

	// notice is a non-fatal warning shown above the active component
	// (e.g. a preset account or role name that was not found).
	notice string

	// provider is the cloud provider for the selected account. It is never nil
	// after newTuiModel, and is re-resolved whenever the account changes.
	provider cloud.Provider

	// Result
	credResult *cloud.Credentials
	credErr    error
	outputErr  error
	outputDone bool

	// Terminal size
	width  int
	height int

	// quitting means the user aborted via ctrl+c (no further action).
	// done means the user finished normally via the done-menu "Quit" choice.
	quitting bool
	done     bool

	// Update check result
	updateVersion string // non-empty if a newer version is available
}

func newTuiModel(cfg *appConfig) tuiModel {
	sp := spinner.New()
	sp.Spinner = spinner.Dot
	sp.Style = spinnerStyle

	m := tuiModel{
		appCfg:  cfg,
		steps:   allStepMeta(),
		current: stepAccount,
		values:  make(map[stepID]string),
		spinner: sp,
		width:   80,
		height:  24,
	}

	m.refreshProvider()
	m.preResolveSteps()
	m.initStep()

	return m
}

// refreshProvider re-resolves the cloud provider after the selected account
// changes. An unknown or unimplemented provider is surfaced as a notice and
// falls back to the default provider, so the wizard stays usable.
func (m *tuiModel) refreshProvider() {
	p, err := resolveProvider(m.account)
	if err != nil {
		m.notice = err.Error()
		p, _ = providers.Get(cloud.DefaultName)
	}

	m.provider = p
	m.retitleForProvider()
}

// providerDisplayName returns the selected provider's display name, or an empty
// string when no provider is resolved yet, which the summary then skips.
func (m tuiModel) providerDisplayName() string {
	if m.provider == nil {
		return ""
	}

	return m.provider.Info().DisplayName
}

// providerARNLabel names the identity-provider field in the selected vendor's
// own vocabulary.
func (m tuiModel) providerARNLabel() string {
	if m.provider == nil {
		return "Identity Provider ARN"
	}

	return m.provider.Info().ProviderARNLabel
}

// retitleForProvider rewrites the sidebar titles that name a provider-specific
// concept, so the wizard speaks the selected vendor's vocabulary.
func (m *tuiModel) retitleForProvider() {
	if m.provider == nil {
		return
	}

	info := m.provider.Info()
	for i := range m.steps {
		if m.steps[i].id == stepPrincipalARN {
			m.steps[i].title = info.ProviderARNLabel
		}
	}
}

func (m tuiModel) Init() tea.Cmd {
	cmds := []tea.Cmd{
		tea.RequestWindowSize,
		m.initCmd(),
	}
	if !viper.GetBool(keyNoUpdateCheck) {
		cmds = append(cmds, checkForUpdate())
	}

	return tea.Batch(cmds...)
}

func (m tuiModel) initCmd() tea.Cmd {
	if m.compType == compInput {
		return m.inputComp.Init()
	}

	if m.compType == compSpinner {
		return m.spinner.Tick
	}

	return nil
}

// ---------------------------------------------------------------------------
// Step initialization: decide what component to show, or auto-skip
// ---------------------------------------------------------------------------

func (m *tuiModel) initStep() {
	cfg := m.appCfg
	m.notice = ""

	if display, ok := m.preset(m.current); ok {
		m.setStepValueWithSource(m.current, display, sourcePreset)
		m.advanceStep()

		return
	}

	switch m.current {
	case stepAccount:
		if len(cfg.config.Accounts) == 0 {
			m.setStepValueWithSource(stepAccount, "(no config)", sourcePreset)
			m.advanceStep()

			return
		}

		if accountName := viper.GetString(keyAccount); accountName != "" {
			acc, err := cfg.config.FindAccountByName(accountName)
			if err == nil {
				m.account = new(acc)
				m.refreshProvider()
				m.setStepValueWithSource(stepAccount, acc.Name, sourcePreset)
				m.preResolveSteps()
				m.advanceStep()

				return
			}

			m.notice = fmt.Sprintf("account %q not found in config — select one manually", accountName)
		}

		m.showSelect(buildAccountSelect(cfg.config.GetAccounts()))

	case stepRole:
		// A role name that matched would have been a preset.
		if roleName := viper.GetString(keyRoleName); roleName != "" && m.account != nil {
			m.notice = fmt.Sprintf("role %q not found in account %q — select one manually", roleName, m.account.Name)
		}

		if m.account != nil && len(m.account.Roles) > 0 {
			m.showSelect(buildRoleSelect(*m.account))
		} else {
			m.showInput(buildRoleARNInput(m.provider))
		}

	case stepRegion:
		m.showSelect(buildRegionSelect(regionListForAccount(m.account, m.provider)))
	case stepEmail:
		m.showInput(buildEmailInput())
	case stepPassword:
		m.showInput(buildPasswordInput())
	case stepIdpURL:
		m.showInput(buildIdpURLInput())
	case stepPrincipalARN:
		m.showInput(buildPrincipalARNInput(m.provider))
	case stepOutputFormat:
		m.showSelect(buildOutputFormatSelect(m.provider))
	case stepCLIProfile:
		m.showInput(buildCLIProfileInput())
	case stepMFA:
		m.showInput(buildMFAInput())

	case stepConfirm:
		m.choiceComp = newChoiceModel("Review and confirm", []string{"Confirm", "Restart"})
		m.compType = compChoice

	case stepFetching:
		m.compType = compSpinner

	case stepDone:
		// Always show errors to the user - never auto-exit on failure.
		if m.credErr != nil || m.outputErr != nil {
			m.choiceComp = newChoiceModel("What next?", []string{"Run again", "Quit"})
			m.compType = compChoice

			return
		}

		format := m.resolveOutputFormat()
		switch format {
		case validators.FormatShell:
			// Shell launches post-TUI. Show result and wait for any key.
			m.compType = compAwaitKey
		case validators.FormatCLIStdout, validators.FormatEnvStdout:
			// Stdout formats: immediately quit. Output prints post-TUI.
			m.done = true
			m.compType = compNone
		default:
			// File-based formats (cli, env): behavior depends on tui_done_action config.
			switch viper.GetString(keyTUIDoneAction) {
			case "menu":
				m.choiceComp = newChoiceModel("What next?", []string{"Run again", "Quit"})
				m.compType = compChoice
			case "wait":
				m.compType = compAwaitKey
			default: // "exit" or empty
				m.done = true
				m.compType = compNone
			}
		}
	}

	// Every rebuild site above falls through to here, so a future one cannot
	// forget to size its component.
	m.resizeComponents()
}

func (m *tuiModel) setStepValueWithSource(id stepID, display, source string) {
	if i := slices.IndexFunc(m.steps, func(s stepMeta) bool { return s.id == id }); i >= 0 {
		m.steps[i].value = display
		m.steps[i].source = source
	}
}

func (m *tuiModel) advanceStep() {
	m.current = min(m.current+1, stepDone)
	m.compType = compNone
	m.initStep()
}

func (m *tuiModel) showSelect(c selectModel) {
	m.selectComp = c
	m.compType = compSelect
}

func (m *tuiModel) showInput(c inputModel) {
	m.inputComp = c
	m.compType = compInput
}

// preResolveSteps marks steps that will be auto-skipped as sourcePreset so the
// sidebar hides them immediately instead of showing them as pending steps until
// the wizard sequentially walks through each one.
func (m *tuiModel) preResolveSteps() {
	for _, s := range m.steps {
		if display, ok := m.preset(s.id); ok {
			m.setStepValueWithSource(s.id, display, sourcePreset)
		}
	}
}

// stepKeys maps the steps that hold a plain value to their Viper keys. Account,
// role and output format have resolution rules of their own.
var stepKeys = map[stepID]string{
	stepRegion:       keyRegion,
	stepEmail:        keyEmail,
	stepPassword:     keyPassword,
	stepIdpURL:       keyIdpURL,
	stepPrincipalARN: keyPrincipalARN,
	stepCLIProfile:   keyCLIProfile,
	stepMFA:          keyMFA,
}

// value returns the effective value of a step: the preset one (flag, env var or
// config), otherwise what the user entered.
func (m tuiModel) value(id stepID) string {
	switch id {
	case stepRole:
		arn, _ := m.presetRole()

		return cmp.Or(arn, m.values[stepRole])
	case stepOutputFormat:
		return m.resolveOutputFormat()
	}

	if key, ok := stepKeys[id]; ok {
		return cmp.Or(resolveString(key, m.account), m.values[id])
	}

	return m.values[id]
}

// preset reports whether a step needs no input from the user, and what to
// display for it. It is the only place that decides which steps are skipped.
// The account step is not covered, choosing an account has side effects.
func (m tuiModel) preset(id stepID) (display string, ok bool) {
	switch id {
	case stepRole:
		_, display = m.presetRole()

		return display, display != ""
	case stepOutputFormat:
		return viper.GetString(keyOutputFormat), viper.IsSet(keyOutputFormat)
	case stepCLIProfile:
		if format := m.resolveOutputFormat(); format != validators.FormatCLI && format != validators.FormatCLIStdout {
			return "(n/a)", true
		}
	}

	if _, plain := stepKeys[id]; !plain {
		return "", false
	}

	val := m.value(id)

	return displayValue(id, val), val != ""
}

// presetRole returns the ARN and the display name of the role given by
// --role-arn or --role-name, or empty strings when there is none.
func (m tuiModel) presetRole() (arn, display string) {
	if arn = viper.GetString(keyRoleARN); arn != "" {
		return arn, arn
	}

	if roleName := viper.GetString(keyRoleName); roleName != "" && m.account != nil {
		if role, err := m.account.FindRoleByName(roleName); err == nil {
			return role.Arn, role.Name
		}
	}

	return "", ""
}

// displayValue returns the form of a step's value that is safe and short enough
// to show.
func displayValue(id stepID, val string) string {
	switch id {
	case stepPassword, stepMFA:
		return "(set)"
	case stepRole, stepPrincipalARN:
		return truncateARN(val)
	}

	return val
}

// resolveOutputFormat returns the effective output format.
// When the flag was not explicitly set (via flag, env, or config), prefer the
// interactive value over the Viper default (validators.FormatCLI) so that the user's TUI
// selection takes effect.
func (m tuiModel) resolveOutputFormat() string {
	if viper.IsSet(keyOutputFormat) {
		return viper.GetString(keyOutputFormat)
	}

	// Prefer the interactive value, falling back to the Viper flag default.
	return cmp.Or(m.values[stepOutputFormat], viper.GetString(keyOutputFormat))
}
