package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/yousysadmin/jc2aws/internal/cloud"
	"github.com/yousysadmin/jc2aws/internal/cloud/providers"
	"github.com/yousysadmin/jc2aws/internal/config"
	"github.com/yousysadmin/jc2aws/internal/validators"
	"github.com/yousysadmin/jc2aws/pkg"
	"github.com/yousysadmin/jc2aws/pkg/update"
)

// appConfig holds resolved configuration and the parsed config file.
// Simple flags (interactive, update, shellScript, configFilePath) live here
// because they don't participate in the account-defaults resolution.
// All other values (email, password, region, etc.) are read from Viper
// with account-level fallback.
type appConfig struct {
	configFilePath string
	shellScript    string
	interactive    bool
	update         bool

	config *config.Config
}

// ---------------------------------------------------------------------------
// Viper key constants
// ---------------------------------------------------------------------------

const (
	keyEmail        = "email"
	keyPassword     = "password"
	keyMFA          = "mfa"
	keyIdpURL       = "idp-url"
	keyRoleName     = "role-name"
	keyRoleARN      = "role-arn"
	keyPrincipalARN = "principal-arn"
	keyRegion       = "region"
	keyProvider     = "provider"
	keyDuration     = "duration"
	keyAccount      = "account"
	keyOutputFormat = "output-format"
	keyCLIProfile   = "cli-profile-name"

	// keyAwsCliProfile is the deprecated spelling of keyCLIProfile.
	keyAwsCliProfile = "aws-cli-profile-name"
	keyNoUpdateCheck = "no-update-check"
	keyShell         = "shell"
	keyShellScript   = "shell-script"
	keyInteractive   = "interactive"
	keyConfig        = "config"
	keyTUIDoneAction = "tui-done-action"

	// Config-file defaults that an account may override. They live under keys
	// of their own, because a value stored under the flag's key would count as
	// explicitly set and win over the account.
	keyDefaultEmail    = "defaults.email"
	keyDefaultPassword = "defaults.password"
	keyDefaultMFA      = "defaults.mfa"
)

// defaultDuration default credential duration in seconds.
const defaultDuration = 3600

// ---------------------------------------------------------------------------
// Account-aware value resolution
// ---------------------------------------------------------------------------

// resolveString returns the value for the given key, taking the first one set:
// the flag or env var, the account value, the config-file default.
func resolveString(key string, acc *config.Account) string {
	if viper.IsSet(key) {
		return viper.GetString(key)
	}

	return cmp.Or(accountString(key, acc), configDefault(key))
}

// accountString returns the account's own value for the given key, or "" when
// there is no account or it does not set one.
func accountString(key string, acc *config.Account) string {
	if acc == nil {
		return ""
	}

	switch key {
	case keyEmail:
		return acc.Email
	case keyPassword:
		return acc.Password
	case keyMFA:
		return acc.MFASecret
	case keyIdpURL:
		return acc.IdpURL
	case keyPrincipalARN:
		return acc.PrincipalARN
	case keyProvider:
		return acc.Provider
	case keyCLIProfile:
		return cmp.Or(acc.CLIProfile, acc.Name)
	}

	return ""
}

// configDefault returns the config-file default for the given key, or "" for a
// key that has none.
func configDefault(key string) string {
	switch key {
	case keyEmail:
		return viper.GetString(keyDefaultEmail)
	case keyPassword:
		return viper.GetString(keyDefaultPassword)
	case keyMFA:
		return viper.GetString(keyDefaultMFA)
	}

	return ""
}

// applyConfigDefaults feeds the config file's top-level settings into Viper.
//
// The email, password and MFA defaults rank below the account, see
// resolveString. The other settings have no account-level counterpart, so they
// go under the flag's own key, guarded by !IsSet to keep flags and env vars on
// top.
//
// NOTE: Do NOT use viper.SetDefault for output-format and duration. Cobra flag
// defaults are picked up by viper.BindPFlags but do NOT make viper.IsSet true.
func applyConfigDefaults(c *config.Config) {
	viper.Set(keyDefaultEmail, c.DefaultEmail)
	viper.Set(keyDefaultPassword, c.DefaultPassword)
	viper.Set(keyDefaultMFA, c.DefaultMFATokenSecret)

	if c.NoUpdateCheck && !viper.IsSet(keyNoUpdateCheck) {
		viper.Set(keyNoUpdateCheck, true)
	}

	if c.DefaultFormat != "" && !viper.IsSet(keyOutputFormat) {
		viper.Set(keyOutputFormat, c.DefaultFormat)
	}

	if c.TUIDoneAction != "" && !viper.IsSet(keyTUIDoneAction) {
		viper.Set(keyTUIDoneAction, c.TUIDoneAction)
	}
}

// applyShellOptions maps the shell flags and env vars onto the shell output
// format. Explicit flags win over env vars, so an env var never overrides an
// explicit --output-format or --shell=false.
func applyShellOptions(cmd *cobra.Command, cfg *appConfig) {
	flags := cmd.Flags()
	envAllowed := !flags.Changed(keyOutputFormat) && !flags.Changed(keyShell)

	if v := os.Getenv("J2A_SHELL"); (v == "true" || v == "1") && envAllowed {
		viper.Set(keyOutputFormat, "shell")
	}

	if v := os.Getenv("J2A_SHELL_SCRIPT"); v != "" {
		cfg.shellScript = v
		if envAllowed {
			viper.Set(keyOutputFormat, "shell")
		}
	}

	// -s / --shell is a convenience alias for --output-format=shell
	if flags.Changed(keyShell) && viper.GetBool(keyShell) {
		viper.Set(keyOutputFormat, "shell")
	}

	// --shell-script implies the shell output format
	if flags.Changed(keyShellScript) {
		cfg.shellScript = viper.GetString(keyShellScript)
		viper.Set(keyOutputFormat, "shell")
	}
}

// resolveDuration returns the duration from user provided via flags if set, otherwise
// falls back to the account's duration if set, then the default.
func resolveDuration(acc *config.Account) int {
	if viper.IsSet(keyDuration) {
		return viper.GetInt(keyDuration)
	}

	if acc != nil && acc.Duration != 0 {
		return acc.Duration
	}

	return defaultDuration
}

// resolveProvider returns the cloud provider selected by flag, env var, or the
// account's `provider:` key, defaulting to AWS.
func resolveProvider(acc *config.Account) (cloud.Provider, error) {
	return providers.Get(resolveString(keyProvider, acc))
}

// ---------------------------------------------------------------------------
// CLI Entrypoint
// ---------------------------------------------------------------------------

func main() {
	cfg := &appConfig{
		config: &config.Config{},
	}

	homeDir, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to determine home directory: %v\n", err)
		os.Exit(1)
	}

	cfg.configFilePath = filepath.Join(homeDir, config.DefaultConfigFileName)

	// Viper setup
	viper.SetEnvPrefix("J2A")
	viper.SetEnvKeyReplacer(strings.NewReplacer("-", "_"))
	viper.AutomaticEnv()

	// Explicit env var bindings for names that don't match the flag -> env
	// for backward compatibly.
	if err := viper.BindEnv(keyRegion, "J2A_REGION", "J2A_AWS_REGION"); err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to bind env var for %s: %v\n", keyRegion, err)
		os.Exit(1)
	}

	if err := viper.BindEnv(keyConfig, "J2A_CONFIG"); err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to bind env var for %s: %v\n", keyConfig, err)
		os.Exit(1)
	}

	// The flag was renamed from --aws-cli-profile-name. Without this the old
	// env var would silently stop being honoured, because AutomaticEnv derives
	// J2A_AWS_CLI_PROFILE_NAME from the deprecated key name alone.
	if err := viper.BindEnv(keyCLIProfile, "J2A_CLI_PROFILE_NAME", "J2A_AWS_CLI_PROFILE_NAME"); err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to bind env var for %s: %v\n", keyCLIProfile, err)
		os.Exit(1)
	}

	rootCmd := &cobra.Command{
		Use:          filepath.Base(os.Args[0]), //"jc2aws-tui",
		Short:        "Get cloud credentials via JumpCloud SSO",
		Long:         "Obtaining temporary AWS or Alibaba Cloud credentials via JumpCloud SAML authentication.",
		Version:      pkg.DisplayVersion(),
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			// The updater needs nothing from the config, and a broken one must
			// not stand in the way of a fixed release.
			if cfg.update {
				return nil
			}

			// Get config file path from Viper
			cfg.configFilePath = viper.GetString(keyConfig)

			cfgFile, err := config.NewConfig(cfg.configFilePath)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					fmt.Fprintf(os.Stderr, "Warning: Config file %s not found\n", cfg.configFilePath)

					return nil
				}

				return fmt.Errorf("failed to load config file %s: %w", cfg.configFilePath, err)
			}

			cfg.config = cfgFile
			applyConfigDefaults(cfgFile)

			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if cfg.update {
				return update.DownloadAndReplace(cmd.Context(), pkg.Version, os.Stdout)
			}

			applyShellOptions(cmd, cfg)

			// Forward the deprecated profile flag before either mode reads it.
			if cmd.Flags().Changed(keyAwsCliProfile) && !cmd.Flags().Changed(keyCLIProfile) {
				viper.Set(keyCLIProfile, viper.GetString(keyAwsCliProfile))
			}

			cfg.interactive = viper.GetBool(keyInteractive)

			if cfg.interactive {
				return runInteractive(cfg)
			}

			return runHeadless(cfg)
		},
	}

	flags := rootCmd.Flags()
	flags.StringVarP(&cfg.configFilePath, keyConfig, "c", cfg.configFilePath, "Path to config file")
	flags.StringP(keyEmail, "e", "", "JumpCloud user email")
	flags.StringP(keyPassword, "p", "", "JumpCloud user password")
	flags.StringP(keyMFA, "m", "", "JumpCloud MFA token or secret")
	flags.String(keyIdpURL, "", "JumpCloud IDP URL")
	flags.String(keyRoleName, "", "Role name (from config)")
	flags.String(keyRoleARN, "", "Role ARN")
	flags.String(keyPrincipalARN, "", "SAML identity provider ARN (AWS principal ARN / Alibaba SAML provider ARN)")
	flags.StringP(keyRegion, "r", "", "Cloud region")
	flags.IntP(keyDuration, "d", defaultDuration, "Credential expiration time in seconds")
	flags.StringP(keyAccount, "a", "", "Account name from config")
	flags.StringP(keyOutputFormat, "f", "cli", "Credential output format (cli, env, cli-stdout, env-stdout, shell)")
	flags.String(keyProvider, "", "Cloud provider (aws, alibaba)")
	flags.String(keyCLIProfile, "", "Cloud CLI profile name")
	flags.String(keyAwsCliProfile, "", "Deprecated: use --cli-profile-name")

	// -s / --shell is a convenience alias for --output-format=shell (backward compat).
	flags.BoolP(keyShell, "s", false, "Launch a shell with cloud credentials (alias for -f shell)")
	flags.String(keyShellScript, "", "Path to shell script to run with cloud credentials (implies -s)")
	flags.BoolP(keyInteractive, "i", false, "Launch interactive TUI wizard")
	flags.BoolVar(&cfg.update, "update", false, "Download and install the latest release")
	flags.Bool(keyNoUpdateCheck, false, "Disable automatic update check")

	// Bind all flags to Viper
	if err := viper.BindPFlags(flags); err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to bind flags: %v\n", err)
		os.Exit(1)
	}

	// Hide the deprecated flag from help only after binding, so the binding
	// itself still registers.
	if err := flags.MarkDeprecated(keyAwsCliProfile, "use --cli-profile-name"); err != nil {
		fmt.Fprintf(os.Stderr, "Error: failed to deprecate flag %s: %v\n", keyAwsCliProfile, err)
		os.Exit(1)
	}

	if err := rootCmd.Execute(); err != nil {
		os.Exit(exitCode(err))
	}
}

// exitCode returns the process exit code for err: the one of the shell or
// script that jc2aws ran, or 1 for everything else.
func exitCode(err error) int {
	// ExitCode is -1 for a process killed by a signal.
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok && exitErr.ExitCode() > 0 {
		return exitErr.ExitCode()
	}

	return 1
}

// runInteractive launches the interactive TUI wizard.
func runInteractive(cfg *appConfig) error {
	// Fail on an unknown --provider like the headless mode does. The wizard
	// itself would fall back to AWS. Account providers are checked on load.
	if _, err := resolveProvider(nil); err != nil {
		return err
	}

	// A preset format skips its step, so check it before authenticating.
	if viper.IsSet(keyOutputFormat) {
		if err := validators.Get(validators.KeyOutputFormat)(viper.GetString(keyOutputFormat)); err != nil {
			return err
		}
	}

	m := newTuiModel(cfg)
	p := tea.NewProgram(m)

	finalModel, err := p.Run()
	if err != nil {
		return err
	}

	fm, ok := finalModel.(tuiModel)
	if !ok {
		return nil
	}

	return finishInteractive(cfg, fm)
}

// finishInteractive reports the wizard's result once the terminal is back to
// normal: it prints the output deferred by the TUI or returns the error.
func finishInteractive(cfg *appConfig, fm tuiModel) error {
	// ctrl+c abort - exit immediately, no shell, no error
	if fm.quitting {
		return nil
	}

	// Credential error - report it
	if fm.credErr != nil {
		return fmt.Errorf("credential error: %w", fm.credErr)
	}

	if fm.credResult == nil {
		return nil
	}

	// The files were not written, so this must not end in a success summary.
	if fm.outputErr != nil {
		return fmt.Errorf("output error: %w", fm.outputErr)
	}

	format := fm.resolveOutputFormat()
	profileName := cmp.Or(
		resolveString(keyCLIProfile, fm.account),
		fm.values[stepCLIProfile],
	)

	// Stdout formats: the credentials themselves are the output and already make
	// success obvious, so no extra summary is printed.
	if format == "cli-stdout" || format == "env-stdout" {
		return outputCredentials(fm.provider, *fm.credResult, format, profileName)
	}

	summary := fm.accountInfoText()

	// Shell: summary to stderr (stdout belongs to the subshell), then launch.
	if format == "shell" {
		fmt.Fprint(os.Stderr, summary)

		return launchShell(fm.provider, *fm.credResult, cfg.shellScript)
	}

	// File-based formats (cli, env): files were already written inside the TUI.
	// Just print the summary. stdout is free.
	_, _ = fmt.Fprint(os.Stdout, summary)

	return nil
}

// runHeadless use CLI without launching the TUI.
// Values must be provided via flags, env vars or config file.
func runHeadless(cfg *appConfig) error {
	var acc *config.Account

	// Resolve account if --account is set
	accountName := viper.GetString(keyAccount)
	if accountName != "" {
		if len(cfg.config.Accounts) == 0 {
			return fmt.Errorf("--account flag can't be used without any pre-configured account")
		}

		found, err := cfg.config.FindAccountByName(accountName)
		if err != nil {
			return fmt.Errorf("failed to resolve --account: %w", err)
		}

		acc = &found
	}

	// Resolve the provider before anything else so an unknown --provider fails
	// immediately, rather than after a full authentication round-trip.
	prov, err := resolveProvider(acc)
	if err != nil {
		return err
	}

	// Resolve all values (Viper flags/env take priority, then account defaults)
	email := resolveString(keyEmail, acc)
	password := resolveString(keyPassword, acc)
	idpURL := resolveString(keyIdpURL, acc)
	mfaToken := resolveString(keyMFA, acc)
	principalARN := resolveString(keyPrincipalARN, acc)
	roleARN := resolveString(keyRoleARN, acc)
	region := resolveString(keyRegion, acc)
	duration := resolveDuration(acc)
	cliProfile := resolveString(keyCLIProfile, acc)

	// Resolve --role-name to ARN if needed
	if roleARN == "" {
		roleName := viper.GetString(keyRoleName)
		if roleName != "" {
			if acc == nil {
				return fmt.Errorf("--role-name requires --account to look the role up in")
			}

			role, err := acc.FindRoleByName(roleName)
			if err != nil {
				return fmt.Errorf("failed to resolve --role-name in account %q: %w", accountName, err)
			}

			roleARN = role.Arn
		}
	}

	// Validate required fields
	required := []struct {
		value string
		flag  string
	}{
		{email, "--email"},
		{password, "--password"},
		{idpURL, "--idp-url"},
		{principalARN, "--principal-arn"},
		{roleARN, "--role-arn"},
		{region, "--region"},
	}
	for _, r := range required {
		if r.value == "" {
			return fmt.Errorf("%s is required (use -i for interactive mode)", r.flag)
		}
	}

	// Validate output format and region up front, before spending a full
	// authentication round-trip.
	format := viper.GetString(keyOutputFormat)
	if err := validators.Get(validators.KeyOutputFormat)(format); err != nil {
		return err
	}

	if err := validators.ProviderAware(validators.KeyRegion, prov)(region); err != nil {
		// The built-in region list can lag behind the provider. Warn instead of blocking.
		fmt.Fprintf(os.Stderr, "Warning: region %q is not in the known %s region list, proceeding anyway\n",
			region, prov.Info().DisplayName)
	}

	// Fetch credentials
	cred, err := getCredentials(context.Background(), credentialRequest{
		Provider:     prov,
		Email:        email,
		Password:     password,
		IdpURL:       idpURL,
		MFA:          mfaToken,
		PrincipalARN: principalARN,
		RoleARN:      roleARN,
		Region:       region,
		Duration:     duration,
	})
	if err != nil {
		return fmt.Errorf("credential error: %w", err)
	}

	// Handle output
	if format == "shell" {
		return launchShell(prov, cred, cfg.shellScript)
	}

	return outputCredentials(prov, cred, format, cliProfile)
}
