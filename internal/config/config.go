// Package config resolves the settings of the hikube command line from
// command line options, environment variables and the shared configuration
// files, with the layout and precedence rules of the AWS CLI:
//
//	~/.hikube/credentials   [default] / [name]           api_key
//	~/.hikube/config        [default] / [profile name]   project_id, output, ...
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// DefaultEndpoint is the public Hikube API.
const DefaultEndpoint = "https://api.hikube.cloud"

// DefaultProfile is the profile used when none is selected.
const DefaultProfile = "default"

// Setting keys, as written in the configuration files.
const (
	KeyAPIKey              = "api_key"
	KeyProjectID           = "project_id"
	KeyOutput              = "output"
	KeyEndpointURL         = "endpoint_url"
	KeyPager               = "cli_pager"
	KeyMaxAttempts         = "max_attempts"
	KeyCABundle            = "ca_bundle"
	KeyParameterValidation = "parameter_validation"
)

// Environment variables.
const (
	EnvAPIKey          = "HIKUBE_API_KEY"
	EnvProjectID       = "HIKUBE_PROJECT_ID"
	EnvProfile         = "HIKUBE_PROFILE"
	EnvEndpointURL     = "HIKUBE_ENDPOINT_URL"
	EnvOutput          = "HIKUBE_DEFAULT_OUTPUT"
	EnvPager           = "HIKUBE_PAGER"
	EnvMaxAttempts     = "HIKUBE_MAX_ATTEMPTS"
	EnvCABundle        = "HIKUBE_CA_BUNDLE"
	EnvConfigFile      = "HIKUBE_CONFIG_FILE"
	EnvCredentialsFile = "HIKUBE_SHARED_CREDENTIALS_FILE"
)

// envByKey maps a setting to the environment variable that overrides it.
var envByKey = map[string]string{
	KeyAPIKey:      EnvAPIKey,
	KeyProjectID:   EnvProjectID,
	KeyOutput:      EnvOutput,
	KeyEndpointURL: EnvEndpointURL,
	KeyPager:       EnvPager,
	KeyMaxAttempts: EnvMaxAttempts,
	KeyCABundle:    EnvCABundle,
}

// KnownKeys lists the settings understood in the configuration files.
func KnownKeys() []string {
	return []string{
		KeyAPIKey, KeyProjectID, KeyOutput, KeyEndpointURL,
		KeyPager, KeyMaxAttempts, KeyCABundle, KeyParameterValidation,
	}
}

// Where a value was found.
const (
	SourceFlag        = "manual"
	SourceEnv         = "env"
	SourceCredentials = "shared-credentials-file"
	SourceConfig      = "config-file"
	SourceDefault     = "default"
	SourceNone        = "None"
)

// Value is a resolved setting and its origin.
type Value struct {
	Value    string
	Source   string // one of the Source constants
	Location string // variable or file the value came from
}

// IsSet reports whether a value was found.
func (v Value) IsSet() bool { return v.Value != "" }

// Config gives access to the settings of one profile.
type Config struct {
	Profile         string
	ProfileExplicit bool // selected with --profile rather than the environment
	ProfileSource   Value
	ConfigPath      string
	CredentialsPath string

	config      *File
	credentials *File
	lookupEnv   func(string) (string, bool)
	getenv      func(string) string
}

// Options tunes Load, mostly for tests.
type Options struct {
	Profile   string                      // value of --profile, empty when not given
	LookupEnv func(string) (string, bool) // defaults to os.LookupEnv
	HomeDir   string                      // defaults to the user's home directory
}

// Load reads the shared configuration files and selects a profile.
func Load(opts Options) (*Config, error) {
	lookupEnv := opts.LookupEnv
	if lookupEnv == nil {
		lookupEnv = os.LookupEnv
	}
	getenv := func(name string) string {
		v, _ := lookupEnv(name)
		return v
	}
	home := opts.HomeDir
	if home == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("locate the home directory: %w", err)
		}
		home = h
	}
	c := &Config{
		lookupEnv:       lookupEnv,
		getenv:          getenv,
		ConfigPath:      filepath.Join(home, ".hikube", "config"),
		CredentialsPath: filepath.Join(home, ".hikube", "credentials"),
	}
	if p := getenv(EnvConfigFile); p != "" {
		c.ConfigPath = expandHome(p, home)
	}
	if p := getenv(EnvCredentialsFile); p != "" {
		c.CredentialsPath = expandHome(p, home)
	}

	switch {
	case opts.Profile != "":
		c.Profile, c.ProfileExplicit = opts.Profile, true
		c.ProfileSource = Value{Value: opts.Profile, Source: SourceFlag, Location: "--profile"}
	case getenv(EnvProfile) != "":
		c.Profile = getenv(EnvProfile)
		c.ProfileSource = Value{Value: c.Profile, Source: SourceEnv, Location: EnvProfile}
	default:
		c.Profile = DefaultProfile
		c.ProfileSource = Value{Source: SourceNone, Location: SourceNone}
	}

	var err error
	if c.config, err = LoadFile(c.ConfigPath); err != nil {
		return nil, fmt.Errorf("read %s: %w", c.ConfigPath, err)
	}
	if c.credentials, err = LoadFile(c.CredentialsPath); err != nil {
		return nil, fmt.Errorf("read %s: %w", c.CredentialsPath, err)
	}
	return c, nil
}

func expandHome(path, home string) string {
	if path == "~" {
		return home
	}
	if strings.HasPrefix(path, "~/") || strings.HasPrefix(path, "~"+string(os.PathSeparator)) {
		return filepath.Join(home, path[2:])
	}
	return path
}

// ProfileSection returns the section of the config file holding a profile.
func ProfileSection(profile string) string {
	if profile == DefaultProfile {
		return DefaultProfile
	}
	return "profile " + profile
}

// ProfileExists reports whether the selected profile is defined in either
// file. The default profile always exists.
func (c *Config) ProfileExists() bool {
	if c.Profile == DefaultProfile {
		return true
	}
	return c.config.HasSection(ProfileSection(c.Profile)) || c.credentials.HasSection(c.Profile)
}

// Profiles returns the names of all configured profiles, sorted.
func (c *Config) Profiles() []string {
	seen := map[string]bool{}
	for _, s := range c.config.Sections() {
		switch {
		case s == DefaultProfile:
			seen[s] = true
		case strings.HasPrefix(s, "profile "):
			seen[strings.TrimSpace(strings.TrimPrefix(s, "profile "))] = true
		}
	}
	for _, s := range c.credentials.Sections() {
		seen[s] = true
	}
	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// FromProfile looks a setting up in the files of the selected profile,
// ignoring the environment. The credentials file is read first, like the AWS
// CLI does for credentials.
func (c *Config) FromProfile(key string) Value {
	if v, ok := c.credentials.Get(c.Profile, key); ok && v != "" {
		return Value{Value: v, Source: SourceCredentials, Location: c.CredentialsPath}
	}
	if v, ok := c.config.Get(ProfileSection(c.Profile), key); ok && v != "" {
		return Value{Value: v, Source: SourceConfig, Location: c.ConfigPath}
	}
	return Value{Source: SourceNone, Location: SourceNone}
}

// Lookup resolves a setting: command line value, then environment variable,
// then the profile.
//
// An API key is bound to one project, so the two travel together: when a
// profile is selected explicitly with --profile, HIKUBE_API_KEY and
// HIKUBE_PROJECT_ID are ignored in favour of that profile's values. Without
// that rule, `--profile staging` would silently keep using the key exported in
// the shell.
func (c *Config) Lookup(key, flagValue string) Value {
	if flagValue != "" {
		return Value{Value: flagValue, Source: SourceFlag, Location: "command line option"}
	}
	env := envByKey[key]
	// With an explicit --profile, the key and the project of that profile win
	// over the environment, which is then only a fallback.
	profileFirst := c.ProfileExplicit && (key == KeyAPIKey || key == KeyProjectID)
	if env != "" && !profileFirst {
		if v := c.getenv(env); v != "" {
			return Value{Value: v, Source: SourceEnv, Location: env}
		}
	}
	if v := c.FromProfile(key); v.IsSet() {
		return v
	}
	if env != "" && profileFirst {
		// The profile does not define it: fall back to the environment.
		if v := c.getenv(env); v != "" {
			return Value{Value: v, Source: SourceEnv, Location: env}
		}
	}
	return Value{Source: SourceNone, Location: SourceNone}
}

// Endpoint returns the API endpoint to call.
func (c *Config) Endpoint(flagValue string) Value {
	if v := c.Lookup(KeyEndpointURL, flagValue); v.IsSet() {
		v.Value = strings.TrimRight(v.Value, "/")
		return v
	}
	return Value{Value: DefaultEndpoint, Source: SourceDefault, Location: SourceDefault}
}

// MaxAttempts returns how many times a request may be sent in total.
func (c *Config) MaxAttempts() (int, error) {
	v := c.Lookup(KeyMaxAttempts, "")
	if !v.IsSet() {
		return 3, nil
	}
	n, err := strconv.Atoi(v.Value)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("invalid %s %q from %s: expected a positive integer", KeyMaxAttempts, v.Value, v.Location)
	}
	return n, nil
}

// ParameterValidation reports whether parameters are checked against the API
// model before a request is sent. It is on unless disabled in the profile.
func (c *Config) ParameterValidation() bool {
	v := c.Lookup(KeyParameterValidation, "")
	if !v.IsSet() {
		return true
	}
	enabled, err := strconv.ParseBool(strings.ToLower(v.Value))
	return err != nil || enabled
}

// Pager returns the pager command. Unlike other settings an empty value is
// meaningful: HIKUBE_PAGER="" or "cli_pager =" turn paging off.
func (c *Config) Pager(fallback string) string {
	if v, ok := c.lookupEnv(EnvPager); ok {
		return v
	}
	if v, ok := c.config.Get(ProfileSection(c.Profile), KeyPager); ok {
		return v
	}
	return fallback
}

// Set stores a setting in the selected profile and saves the file it belongs
// to: the API key goes to the credentials file, everything else to the config
// file.
func (c *Config) Set(key, value string) error {
	if key == KeyAPIKey {
		c.credentials.Set(c.Profile, key, value)
		return c.credentials.Save()
	}
	c.config.Set(ProfileSection(c.Profile), key, value)
	return c.config.Save()
}

// MaskSecret hides all but the last four characters of a secret, the way
// `aws configure list` does.
func MaskSecret(s string) string {
	if s == "" {
		return ""
	}
	if len(s) <= 4 {
		return strings.Repeat("*", len(s))
	}
	return strings.Repeat("*", 16) + s[len(s)-4:]
}
