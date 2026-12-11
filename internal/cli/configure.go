package cli

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/piellick/hikube-cli/internal/config"
	"github.com/piellick/hikube-cli/internal/output"
)

// exitError ends the command with a given status and no message.
type exitError struct{ code int }

func (e *exitError) Error() string { return fmt.Sprintf("exit status %d", e.code) }

func (a *App) configureCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:                        "configure",
		Short:                      "Configure credentials and settings",
		SuggestionsMinimumDistance: 2,
		Long: `Configure the credentials and settings of the Hikube CLI.

Run without a subcommand, it prompts for the API key, the default project and
the default output format, and saves them in the profile selected with
--profile ("default" otherwise). Press Enter to keep the value shown between
brackets.

The API key is written to ~/.hikube/credentials and the other settings to
~/.hikube/config. Both files use the INI layout of the AWS CLI: one section
per profile, "[name]" in the credentials file and "[profile name]" in the
config file. They are created readable by their owner only.

An API key is created in the Hikube console, in the settings of a project
("API keys"). It is bound to that project: the project ID is the UUID that
follows /projects/ in the sample call the console shows with the new key.`,
		Example: `  hikube configure
  hikube configure --profile staging
  hikube configure set output table
  hikube configure get project_id
  hikube configure list`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 && args[0] == "help" {
				return cmd.Help()
			}
			if len(args) > 0 {
				return usagef("argument subcommand: Invalid choice: %q%s", args[0], suggestions(cmd, args[0]))
			}
			return a.configureInteractive()
		},
	}

	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "Show the settings in use and where each one comes from",
		Long: `Show the profile, API key, project, endpoint and output format the CLI
would use, and whether each value comes from an environment variable or from
one of the configuration files. The API key is masked.`,
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error { return a.configureList() },
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "get <setting>",
		Short: "Print a setting of the profile",
		Long: `Print the value a setting has in the configuration files for the selected
profile. Environment variables are not considered. The command prints nothing
and exits with status 1 when the setting is not set.

Settings: ` + strings.Join(config.KnownKeys(), ", ") + `.`,
		Args:      exactArgs(1, "setting"),
		ValidArgs: config.KnownKeys(),
		RunE: func(_ *cobra.Command, args []string) error {
			cfg, err := a.loadConfig()
			if err != nil {
				return err
			}
			v := cfg.FromProfile(args[0])
			if !v.IsSet() {
				return &exitError{code: 1}
			}
			fmt.Fprintln(a.opts.Stdout, v.Value)
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "set <setting> <value>",
		Short: "Change a setting of the profile",
		Long: `Write a setting to the configuration files for the selected profile. The
API key goes to the credentials file, every other setting to the config file.
The rest of the files is left untouched.

Settings: ` + strings.Join(config.KnownKeys(), ", ") + `.`,
		Args: exactArgs(2, "setting", "value"),
		ValidArgsFunction: func(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
			if len(args) == 0 {
				return config.KnownKeys(), cobra.ShellCompDirectiveNoFileComp
			}
			if len(args) == 1 && args[0] == config.KeyOutput {
				return output.Formats(), cobra.ShellCompDirectiveNoFileComp
			}
			return nil, cobra.ShellCompDirectiveNoFileComp
		},
		RunE: func(_ *cobra.Command, args []string) error {
			key, value := args[0], args[1]
			if !knownKey(key) {
				return usagef("unknown setting %q, must be one of: %s", key, strings.Join(config.KnownKeys(), ", "))
			}
			if key == config.KeyOutput && !output.ValidFormat(value) {
				return usagef("invalid output format %q (choose from %s)", value, strings.Join(output.Formats(), ", "))
			}
			cfg, err := a.loadConfig()
			if err != nil {
				return err
			}
			if err := cfg.Set(key, value); err != nil {
				return failf("%v", err)
			}
			return nil
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "list-profiles",
		Short: "List the profiles defined in the configuration files",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			cfg, err := a.loadConfig()
			if err != nil {
				return err
			}
			for _, name := range cfg.Profiles() {
				fmt.Fprintln(a.opts.Stdout, name)
			}
			return nil
		},
	})
	return cmd
}

func knownKey(key string) bool {
	for _, k := range config.KnownKeys() {
		if k == key {
			return true
		}
	}
	return false
}

func exactArgs(n int, names ...string) cobra.PositionalArgs {
	return func(_ *cobra.Command, args []string) error {
		if len(args) < n {
			return usagef("the following arguments are required: %s", strings.Join(names[len(args):], ", "))
		}
		if len(args) > n {
			return usagef("Unknown options: %s", strings.Join(args[n:], ", "))
		}
		return nil
	}
}

func (a *App) configureInteractive() error {
	cfg, err := a.loadConfig()
	if err != nil {
		return err
	}
	reader := bufio.NewReader(a.opts.Stdin)
	out := a.opts.Stdout

	prompt := func(label, current string, secret bool) (string, error) {
		shown := current
		if shown == "" {
			shown = "None"
		} else if secret {
			shown = config.MaskSecret(current)
		}
		fmt.Fprintf(out, "%s [%s]: ", label, shown)
		if secret && a.opts.StdinIsTerminal {
			if f, ok := a.opts.Stdin.(*os.File); ok {
				data, err := term.ReadPassword(int(f.Fd()))
				fmt.Fprintln(out)
				return strings.TrimSpace(string(data)), err
			}
		}
		line, err := reader.ReadString('\n')
		if err != nil && line == "" {
			fmt.Fprintln(out)
			return "", nil // end of input: keep the current value
		}
		return strings.TrimSpace(line), nil
	}

	key, err := prompt("Hikube API Key", cfg.FromProfile(config.KeyAPIKey).Value, true)
	if err != nil {
		return failf("read the API key: %v", err)
	}
	project, err := prompt("Default project ID", cfg.FromProfile(config.KeyProjectID).Value, false)
	if err != nil {
		return failf("read the project ID: %v", err)
	}
	format, err := prompt("Default output format", cfg.FromProfile(config.KeyOutput).Value, false)
	if err != nil {
		return failf("read the output format: %v", err)
	}
	if format != "" && !output.ValidFormat(format) {
		return usagef("invalid output format %q (choose from %s)", format, strings.Join(output.Formats(), ", "))
	}

	if key != "" && !strings.HasPrefix(key, "sk_hk_") {
		fmt.Fprintln(a.opts.Stderr, "Warning: Hikube API keys normally start with \"sk_hk_\". The value was saved as entered.")
	}
	for _, setting := range []struct{ key, value string }{
		{config.KeyAPIKey, key},
		{config.KeyProjectID, project},
		{config.KeyOutput, format},
	} {
		if setting.value == "" {
			continue
		}
		if err := cfg.Set(setting.key, setting.value); err != nil {
			return failf("%v", err)
		}
	}
	return nil
}

func (a *App) configureList() error {
	cfg, err := a.loadConfig()
	if err != nil {
		return err
	}
	if !cfg.ProfileExists() {
		return configf("The config profile (%s) could not be found", cfg.Profile)
	}
	// Same columns as `aws configure list`, sized to their content: project
	// IDs and endpoints are wider than the fixed columns of the AWS CLI.
	type line struct{ name, value, kind, location string }
	lines := []line{
		{"Name", "Value", "Type", "Location"},
		{"----", "-----", "----", "--------"},
	}
	show := func(name string, v config.Value, secret bool) {
		value := v.Value
		switch {
		case value == "":
			value = "<not set>"
		case secret:
			value = config.MaskSecret(value)
		}
		location := v.Location
		if v.Source == config.SourceCredentials || v.Source == config.SourceConfig {
			location = abbreviateHome(location, a.opts.HomeDir)
		}
		lines = append(lines, line{name, value, v.Source, location})
	}
	show("profile", cfg.ProfileSource, false)
	show(config.KeyAPIKey, cfg.Lookup(config.KeyAPIKey, ""), true)
	show(config.KeyProjectID, cfg.Lookup(config.KeyProjectID, a.globals.projectID), false)
	show(config.KeyEndpointURL, cfg.Endpoint(a.globals.endpointURL), false)
	show(config.KeyOutput, cfg.Lookup(config.KeyOutput, a.globals.output), false)

	var nameWidth, valueWidth, kindWidth int
	for _, l := range lines {
		nameWidth = max(nameWidth, len(l.name))
		valueWidth = max(valueWidth, len(l.value))
		kindWidth = max(kindWidth, len(l.kind))
	}
	for _, l := range lines {
		fmt.Fprintf(a.opts.Stdout, "%*s    %*s    %*s    %s\n", nameWidth, l.name, valueWidth, l.value, kindWidth, l.kind, l.location)
	}
	return nil
}

func abbreviateHome(path, home string) string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if home != "" && strings.HasPrefix(path, home+string(os.PathSeparator)) {
		return "~" + path[len(home):]
	}
	return path
}
