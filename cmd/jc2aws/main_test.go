package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/yousysadmin/jc2aws/internal/cloud"
	"github.com/yousysadmin/jc2aws/internal/config"
)

// resetViper resets Viper's global state. Call this in every test that
// touches Viper. Note: we do NOT call viper.SetDefault for output-format
// and duration because those defaults come from cobra flag definitions
// (via BindPFlags), which aren't available in unit tests. Tests that need
// those defaults should use viper.Set() explicitly.
func resetViper() {
	viper.Reset()
}

// ---------------------------------------------------------------------------
// resolveString tests
// ---------------------------------------------------------------------------

func TestResolveString_ViperSetWins(t *testing.T) {
	resetViper()
	viper.Set(keyEmail, "flag@example.com")

	acc := &config.Account{Email: "acc@example.com"}
	got := resolveString(keyEmail, acc)
	if got != "flag@example.com" {
		t.Errorf("resolveString: want %q (Viper), got %q", "flag@example.com", got)
	}
}

func TestResolveString_FallsBackToAccount(t *testing.T) {
	resetViper()

	acc := &config.Account{Email: "acc@example.com"}
	got := resolveString(keyEmail, acc)
	if got != "acc@example.com" {
		t.Errorf("resolveString: want %q (account), got %q", "acc@example.com", got)
	}
}

func TestResolveString_NilAccountReturnsEmpty(t *testing.T) {
	resetViper()

	got := resolveString(keyEmail, nil)
	if got != "" {
		t.Errorf("resolveString: want empty, got %q", got)
	}
}

func TestResolveString_AllAccountFields(t *testing.T) {
	resetViper()

	acc := &config.Account{
		Email:        "e",
		Password:     "p",
		MFASecret:    "m",
		IdpURL:       "u",
		PrincipalARN: "a",
		CLIProfile:   "c",
		Name:         "myacc",
	}

	tests := []struct {
		key  string
		want string
	}{
		{keyEmail, "e"},
		{keyPassword, "p"},
		{keyMFA, "m"},
		{keyIdpURL, "u"},
		{keyPrincipalARN, "a"},
		{keyCLIProfile, "c"},
	}
	for _, tt := range tests {
		got := resolveString(tt.key, acc)
		if got != tt.want {
			t.Errorf("resolveString(%q): want %q, got %q", tt.key, tt.want, got)
		}
	}
}

func TestResolveString_CLIProfileFallsBackToName(t *testing.T) {
	resetViper()

	acc := &config.Account{Name: "staging", CLIProfile: ""}
	got := resolveString(keyCLIProfile, acc)
	if got != "staging" {
		t.Errorf("resolveString(%q): want %q (account name), got %q", keyCLIProfile, "staging", got)
	}
}

func TestResolveString_ConfigDefaults(t *testing.T) {
	conf := &config.Config{
		DefaultEmail:          "default@example.com",
		DefaultPassword:       "default-password",
		DefaultMFATokenSecret: "DEFAULTSECRET",
	}
	own := &config.Account{Email: "acc@example.com", Password: "acc-password", MFASecret: "ACCSECRET"}

	tests := []struct {
		name string
		flag bool
		acc  *config.Account
		want [3]string // email, password, mfa
	}{
		{"account wins", false, own, [3]string{"acc@example.com", "acc-password", "ACCSECRET"}},
		{"blank account uses defaults", false, &config.Account{Name: "a"}, [3]string{"default@example.com", "default-password", "DEFAULTSECRET"}},
		{"no account uses defaults", false, nil, [3]string{"default@example.com", "default-password", "DEFAULTSECRET"}},
		{"flag wins over both", true, own, [3]string{"flag", "flag", "flag"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetViper()
			t.Cleanup(resetViper)

			keys := [3]string{keyEmail, keyPassword, keyMFA}
			if tt.flag {
				for _, key := range keys {
					viper.Set(key, "flag")
				}
			}

			applyConfigDefaults(conf)

			for i, key := range keys {
				if got := resolveString(key, tt.acc); got != tt.want[i] {
					t.Errorf("resolveString(%q) = %q, want %q", key, got, tt.want[i])
				}
			}
		})
	}
}

// ---------------------------------------------------------------------------
// resolveDuration tests
// ---------------------------------------------------------------------------

func TestResolveDuration_ViperSetWins(t *testing.T) {
	resetViper()
	viper.Set(keyDuration, 1800)

	acc := &config.Account{Duration: 7200}
	got := resolveDuration(acc)
	if got != 1800 {
		t.Errorf("resolveDuration: want 1800 (Viper), got %d", got)
	}
}

func TestResolveDuration_FallsBackToAccount(t *testing.T) {
	resetViper()

	acc := &config.Account{Duration: 7200}
	got := resolveDuration(acc)
	if got != 7200 {
		t.Errorf("resolveDuration: want 7200 (account), got %d", got)
	}
}

func TestResolveDuration_FallsBackToDefault(t *testing.T) {
	resetViper()

	got := resolveDuration(nil)
	if got != 3600 {
		t.Errorf("resolveDuration: want 3600 (default), got %d", got)
	}
}

func TestResolveDuration_AccountZeroUsesDefault(t *testing.T) {
	resetViper()

	acc := &config.Account{Duration: 0}
	got := resolveDuration(acc)
	if got != 3600 {
		t.Errorf("resolveDuration: want 3600 (default), got %d", got)
	}
}

// ---------------------------------------------------------------------------
// appConfig defaults
// ---------------------------------------------------------------------------

func TestAppConfigDefaults(t *testing.T) {
	resetViper()

	cfg := &appConfig{
		config: &config.Config{},
	}

	// In real usage, cobra flag defaults provide output-format="cli" and
	// duration=3600 via BindPFlags. In unit tests without cobra, these
	// are empty/zero. The hardcoded defaultDuration constant covers duration.
	if defaultDuration != 3600 {
		t.Errorf("defaultDuration constant: want 3600, got %d", defaultDuration)
	}

	// appConfig itself should only have config-related fields
	if cfg.interactive {
		t.Error("interactive should be false by default")
	}

	if cfg.update {
		t.Error("update should be false by default")
	}
}

func TestFinishInteractive_OutputErrorIsReturned(t *testing.T) {
	resetViper()
	t.Cleanup(resetViper)

	cred := testCred()
	wantErr := errors.New("disk full")
	m := tuiModel{appCfg: newTestConfig(nil), provider: testProvider(), credResult: &cred, outputErr: wantErr, done: true}

	stdout, err := captureStdout(t, func() error { return finishInteractive(m.appCfg, m) })
	if !errors.Is(err, wantErr) {
		t.Errorf("finishInteractive() error = %v, want %v", err, wantErr)
	}

	if stdout != "" {
		t.Errorf("finishInteractive() printed %q after a failed write", stdout)
	}
}

func TestRunInteractive_UnknownProviderIsRejected(t *testing.T) {
	resetViper()
	t.Cleanup(resetViper)
	viper.Set(keyProvider, "gcp")

	if err := runInteractive(newTestConfig(nil)); !errors.Is(err, cloud.ErrUnknownProvider) {
		t.Errorf("runInteractive() error = %v, want %v", err, cloud.ErrUnknownProvider)
	}
}

func TestApplyShellOptions(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		env        map[string]string
		wantFormat string
		wantScript string
	}{
		{"nothing set", nil, nil, "cli", ""},
		{"--shell", []string{"--shell"}, nil, "shell", ""},
		{"--shell=false", []string{"--shell=false"}, nil, "cli", ""},
		{"--shell-script", []string{"--shell-script=x.sh"}, nil, "shell", "x.sh"},
		{"J2A_SHELL", nil, map[string]string{"J2A_SHELL": "1"}, "shell", ""},
		{"--shell=false beats J2A_SHELL", []string{"--shell=false"}, map[string]string{"J2A_SHELL": "1"}, "cli", ""},
		{"--output-format beats J2A_SHELL", []string{"--output-format=env"}, map[string]string{"J2A_SHELL": "1"}, "env", ""},
		{"J2A_SHELL_SCRIPT", nil, map[string]string{"J2A_SHELL_SCRIPT": "y.sh"}, "shell", "y.sh"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetViper()
			t.Cleanup(resetViper)
			t.Setenv("J2A_SHELL", tt.env["J2A_SHELL"])
			t.Setenv("J2A_SHELL_SCRIPT", tt.env["J2A_SHELL_SCRIPT"])

			cmd := &cobra.Command{}
			cmd.Flags().Bool(keyShell, false, "")
			cmd.Flags().String(keyShellScript, "", "")
			cmd.Flags().String(keyOutputFormat, "cli", "")
			if err := viper.BindPFlags(cmd.Flags()); err != nil {
				t.Fatal(err)
			}

			if err := cmd.ParseFlags(tt.args); err != nil {
				t.Fatal(err)
			}

			cfg := newTestConfig(nil)
			applyShellOptions(cmd, cfg)

			if got := viper.GetString(keyOutputFormat); got != tt.wantFormat {
				t.Errorf("output format = %q, want %q", got, tt.wantFormat)
			}

			if cfg.shellScript != tt.wantScript {
				t.Errorf("shell script = %q, want %q", cfg.shellScript, tt.wantScript)
			}
		})
	}
}

func TestExitCodeFollowsTheScript(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("needs /bin/sh")
	}

	t.Setenv("SHELL", "/bin/sh")
	script := filepath.Join(t.TempDir(), "script.sh")
	if err := os.WriteFile(script, []byte("exit 7\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if got := exitCode(launchShell(testProvider(), testCred(), script)); got != 7 {
		t.Errorf("exitCode() = %d, want 7", got)
	}

	if got := exitCode(errors.New("other")); got != 1 {
		t.Errorf("exitCode() = %d for a plain error, want 1", got)
	}
}

func TestRunInteractive_InvalidOutputFormatIsRejected(t *testing.T) {
	resetViper()
	t.Cleanup(resetViper)
	viper.Set(keyOutputFormat, "bogus")

	err := runInteractive(newTestConfig(nil))
	if err == nil || !strings.Contains(err.Error(), "invalid output format") {
		t.Errorf("runInteractive() error = %v, want an invalid output format", err)
	}
}
