package tunnel

import (
	"context"
	"regexp"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// Short-lived database credentials, fetched with the cloud CLI at connect time.
// AWS: aws rds generate-db-auth-token (AWS CLI reference, 2026-12-02).
// Azure: az account get-access-token --resource-type oss-rdbms (Microsoft Learn, 2026-12-02).

// CredentialSpec is one of AWSRDSIAMSpec or AzureEntraSpec.
type CredentialSpec interface{ credKind() string }

// AWSRDSIAMSpec asks for an RDS IAM authentication token (valid 15 minutes; used once, at connect).
type AWSRDSIAMSpec struct {
	Host    string
	Port    int
	User    string
	Profile string
	Region  string // derived from an RDS host name when empty
}

func (AWSRDSIAMSpec) credKind() string { return "aws-rds-iam" }

// AzureEntraSpec asks for a Microsoft Entra access token for Azure Database for PostgreSQL or MySQL.
type AzureEntraSpec struct {
	Subscription, Tenant string
	// Resource overrides the default (the open-source databases resource type).
	Resource string
}

func (AzureEntraSpec) credKind() string { return "azure-entra" }

var rdsRegion = regexp.MustCompile(`\.([a-z]{2}(?:-[a-z]+)+-\d)\.rds\.amazonaws\.com`)

// ParseCredential builds a CredentialSpec from connection settings (the options after "credential.").
func ParseCredential(settings map[string]string, host string, port int, user string) (CredentialSpec, error) {
	get := func(k string) string { return strings.TrimSpace(settings[k]) }
	switch kind := get("kind"); kind {
	case "aws-rds-iam":
		if user == "" {
			return nil, errs.New(errs.InvalidArgument, "IAM database login needs the database user name.").WithDetail("field: user")
		}
		s := AWSRDSIAMSpec{Host: host, Port: port, User: user, Profile: get("aws.profile"), Region: get("aws.region")}
		if s.Region == "" {
			if m := rdsRegion.FindStringSubmatch(host); m != nil {
				s.Region = m[1]
			}
		}
		return s, nil
	case "azure-entra":
		return AzureEntraSpec{Subscription: get("azure.subscription"), Tenant: get("azure.tenant"), Resource: get("azure.resource")}, nil
	default:
		return nil, errs.Newf(errs.InvalidArgument, "Unknown credential kind %q.", kind).
			WithHint("Use password, aws-rds-iam or azure-entra.").WithDetail("field: credential.kind")
	}
}

// Token runs the CLI and returns the token as a Secret. Failures are AUTH_FAILED with a hint.
func Token(ctx context.Context, spec CredentialSpec, opts ...Option) (domain.Secret, error) {
	c := newConfig(opts)
	var bin, label string
	var args []string
	var h hintCtx
	switch s := spec.(type) {
	case AWSRDSIAMSpec:
		bin, label, h = "aws", "AWS", hintCtx{profile: s.Profile, region: s.Region}
		args = []string{"rds", "generate-db-auth-token", "--hostname", s.Host, "--port", itoa(s.Port), "--username", s.User}
		if s.Region != "" {
			args = append(args, "--region", s.Region)
		}
		if s.Profile != "" {
			args = append(args, "--profile", s.Profile)
		}
	case AzureEntraSpec:
		bin, label = "az", "Azure"
		args = []string{"account", "get-access-token", "--query", "accessToken", "--output", "tsv"}
		if s.Resource != "" {
			args = append(args, "--resource", s.Resource)
		} else {
			args = append(args, "--resource-type", "oss-rdbms")
		}
		if s.Subscription != "" {
			args = append(args, "--subscription", s.Subscription)
		}
		if s.Tenant != "" {
			args = append(args, "--tenant", s.Tenant)
		}
	default:
		return "", errs.New(errs.InvalidArgument, "Unknown credential kind.")
	}
	var tok string
	err := c.stage("get database token", func() (string, error) {
		if _, err := c.runner.LookPath(bin); err != nil {
			return "", missingCLI(bin)
		}
		res, err := c.runner.Run(ctx, Cmd{Name: bin, Args: args})
		if err != nil {
			return "", errs.Wrap(errs.AuthFailed, label+" CLI could not run.", err)
		}
		if res.ExitCode != 0 {
			return "", explain(errs.AuthFailed, label, res.Stderr+"\n"+res.Stdout, h)
		}
		if tok = strings.TrimSpace(res.Stdout); tok == "" || strings.ContainsAny(tok, "\r\n") {
			return "", errs.Newf(errs.AuthFailed, "%s CLI returned no token.", label).WithHint("Run the command in a terminal to see what it prints.")
		}
		return "", nil
	})
	if err != nil {
		return "", err
	}
	return domain.Secret(tok), nil
}
