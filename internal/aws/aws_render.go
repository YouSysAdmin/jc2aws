package aws

import (
	"cmp"
	"fmt"
	"path/filepath"
	"time"

	"github.com/yousysadmin/jc2aws/internal/cloud"
	"github.com/yousysadmin/jc2aws/internal/inifile"
)

// renderCredentialsINI renders an ~/.aws/credentials file with profileName set
// to the given credentials. When inputIniFile exists the rest of its content is
// preserved.
func renderCredentialsINI(profileName, inputIniFile string, cred cloud.Credentials) ([]byte, error) {
	pairs := []inifile.Pair{
		{Key: "aws_access_key_id", Value: cred.AccessKeyID},
		{Key: "aws_secret_access_key", Value: cred.SecretAccessKey},
		{Key: "aws_session_token", Value: cred.SessionToken},
	}
	if cred.Expiration != nil {
		pairs = append(pairs, inifile.Pair{Key: "expiration", Value: cred.Expiration.Format(time.RFC3339)})
	}

	return inifile.SetFile(inputIniFile, cmp.Or(profileName, DefaultAwsProfileName), pairs)
}

// renderConfigINI renders an ~/.aws/config file with profileName set to the
// credential region. When inputIniFile exists the rest of its content is
// preserved.
func renderConfigINI(profileName, inputIniFile string, cred cloud.Credentials) ([]byte, error) {
	section := cmp.Or(profileName, DefaultAwsProfileName)
	if section != DefaultAwsProfileName {
		section = "profile " + section
	}

	return inifile.SetFile(inputIniFile, section, []inifile.Pair{{Key: "region", Value: cred.Region}})
}

// CLIFiles renders ~/.aws/credentials and ~/.aws/config, in that order, merging
// into whatever already exists at those paths. Nothing is written to disk.
func (*Provider) CLIFiles(homeDir, profileName string, cred cloud.Credentials) ([]cloud.File, error) {
	credPath := filepath.Join(homeDir, ".aws", "credentials")
	confPath := filepath.Join(homeDir, ".aws", "config")

	credData, err := renderCredentialsINI(profileName, credPath, cred)
	if err != nil {
		return nil, fmt.Errorf("failed to prepare AWS credentials: %w", err)
	}

	confData, err := renderConfigINI(profileName, confPath, cred)
	if err != nil {
		return nil, fmt.Errorf("failed to prepare AWS config: %w", err)
	}

	return []cloud.File{
		{Path: credPath, Data: credData},
		{Path: confPath, Data: confData},
	}, nil
}

// StdoutProfile renders a self-contained AWS credentials profile, with no
// on-disk merge, for the "cli-stdout" output format.
func (*Provider) StdoutProfile(profileName string, cred cloud.Credentials) ([]byte, error) {
	return renderCredentialsINI(profileName, "", cred)
}
