package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/piellick/hikube-cli/internal/apimodel"
	"github.com/piellick/hikube-cli/internal/config"
	"github.com/piellick/hikube-cli/internal/ojson"
)

// Hikube buckets speak the S3 protocol: once a bucket and a user exist, the
// objects are managed with the AWS CLI itself (aws s3 ...), or any S3 client.
// The only glue missing is getting the credentials the Hikube API returns,
// once, into an AWS profile. That is what --aws-profile does on the two
// operations that return S3 credentials.

const flagAWSProfile = "aws-profile"

// extensionFor returns the extension of a generated operation, if any.
func (a *App) extensionFor(op *apimodel.Operation) *extension {
	switch op.ID {
	case "BucketService_CreateUser", "BucketService_RotateUserCredentials":
		return a.awsProfileExtension()
	}
	return nil
}

// serviceExtras returns the hand-written commands of a service.
func (a *App) serviceExtras(svc *apimodel.Service) []*cobra.Command {
	var out []*cobra.Command
	if c := a.waitCommand(svc); c != nil {
		out = append(out, c)
	}
	if svc.Name == "kubernetes" {
		if c := a.updateKubeconfigCommand(svc); c != nil {
			out = append(out, c)
		}
	}
	return out
}

func (a *App) awsProfileExtension() *extension {
	var profile string
	return &extension{
		flags: func(fs *pflag.FlagSet) {
			if fs.Lookup(flagAWSProfile) != nil {
				return // the API grew a parameter of that name: it wins
			}
			fs.StringVar(&profile, flagAWSProfile, "", "Also save the S3 credentials returned by this operation, and the S3 endpoint of the bucket, in the named AWS CLI profile (~/.aws/credentials and ~/.aws/config), so that the AWS CLI and the AWS SDKs can use the bucket with --profile. An existing AWS profile is only updated if it already points to the same endpoint. The endpoint_url setting requires AWS CLI 2.13 or later.")
		},
		after: func(ctx context.Context, s *session, _ *cobra.Command, input *ojson.Map, response any) error {
			if profile == "" {
				return nil
			}
			return a.saveAWSProfile(ctx, s, profile, input, response)
		},
	}
}

func (a *App) saveAWSProfile(ctx context.Context, s *session, profile string, input *ojson.Map, response any) error {
	text := func(path ...string) string {
		v, _ := lookupPath(response, path)
		str, _ := v.(string)
		return str
	}
	accessKey, secretKey := text("secrets", "accessKeyId"), text("secrets", "accessSecretKey")
	if accessKey == "" || secretKey == "" {
		return failf("the response carries no S3 credentials: AWS profile %q was not written", profile)
	}
	endpoint, bucket := text("endpoint"), text("bucketName")
	if endpoint == "" {
		// The rotation response has the credentials only: read the bucket.
		get, err := a.findOperation("bucket", "GetBucket")
		if err != nil {
			return err
		}
		name, _ := input.Get("bucketName")
		in := ojson.NewMap()
		in.Set("name", name)
		desc, err := s.call(ctx, get, in)
		if err != nil {
			return fmt.Errorf("the credentials above are valid, but AWS profile %q was not written: %w", profile, err)
		}
		if v, ok := lookupPath(desc, []string{"endpoint"}); ok {
			endpoint, _ = v.(string)
		}
		if v, ok := lookupPath(desc, []string{"bucketName"}); ok {
			bucket, _ = v.(string)
		}
	}
	if endpoint == "" {
		return failf("the API returned no S3 endpoint for the bucket: AWS profile %q was not written", profile)
	}
	if !strings.Contains(endpoint, "://") {
		endpoint = "https://" + endpoint
	}

	credentialsPath, configPath := a.awsFiles()
	credentials, err := config.LoadFile(credentialsPath)
	if err != nil {
		return failf("read %s: %v", credentialsPath, err)
	}
	awsConfig, err := config.LoadFile(configPath)
	if err != nil {
		return failf("read %s: %v", configPath, err)
	}
	section := config.ProfileSection(profile)

	// Never take over a profile that belongs to something else.
	if credentials.HasSection(profile) || awsConfig.HasSection(section) {
		current, _ := awsConfig.Get(section, "endpoint_url")
		if strings.TrimRight(current, "/") != strings.TrimRight(endpoint, "/") {
			return failf("AWS profile %q already exists and does not point to %s: it was left untouched.\n"+
				"The credentials above are valid; choose another name for --%s or configure the profile yourself.",
				profile, endpoint, flagAWSProfile)
		}
	}

	credentials.Set(profile, "aws_access_key_id", accessKey)
	credentials.Set(profile, "aws_secret_access_key", secretKey)
	if err := credentials.Save(); err != nil {
		return failf("write %s: %v", credentialsPath, err)
	}
	awsConfig.Set(section, "endpoint_url", endpoint)
	if err := awsConfig.Save(); err != nil {
		return failf("write %s: %v", configPath, err)
	}

	fmt.Fprintf(a.opts.Stderr, "\nSaved the S3 credentials in the AWS CLI profile %q (%s, %s).\n",
		profile, abbreviateHome(credentialsPath, a.opts.HomeDir), abbreviateHome(configPath, a.opts.HomeDir))
	if bucket != "" {
		fmt.Fprintf(a.opts.Stderr, "Try it: aws s3 ls s3://%s/ --profile %s\n", bucket, profile)
	}
	return nil
}

// awsFiles returns the shared credentials and config files of the AWS CLI.
func (a *App) awsFiles() (credentials, cfg string) {
	home := a.opts.HomeDir
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	credentials = filepath.Join(home, ".aws", "credentials")
	cfg = filepath.Join(home, ".aws", "config")
	if v, ok := a.opts.LookupEnv("AWS_SHARED_CREDENTIALS_FILE"); ok && v != "" {
		credentials = v
	}
	if v, ok := a.opts.LookupEnv("AWS_CONFIG_FILE"); ok && v != "" {
		cfg = v
	}
	return credentials, cfg
}
