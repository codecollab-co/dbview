package tunnel

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/codecollab-co/dbview/core/errs"
)

// hintCtx is what hints may mention.
type hintCtx struct{ profile, region string }

func (h hintCtx) withProfile(base string) string {
	if h.profile == "" {
		return base
	}
	return base + " --profile " + h.profile
}

type rule struct {
	re   *regexp.Regexp
	msg  string
	hint func(hintCtx) string
}

func text(s string) func(hintCtx) string { return func(hintCtx) string { return s } }

// rules map the text a cloud CLI prints to one clear message. The first match wins.
// The patterns come from each tool's documented errors and are kept in this one
// table so a changed message is a one-line fix.
var rules = []rule{
	{regexp.MustCompile(`(?i)port .*(already )?in use|address already in use|EADDRINUSE|bind:.*in use`),
		"The local port for the tunnel is already in use.", text("Close the program that uses it or try again; DBView picks a free port each time.")},
	{regexp.MustCompile(`(?i)SessionManagerPlugin is not found|session-manager-plugin.*(not found|not installed|No such file)`),
		"The AWS Session Manager plugin is missing.", text("Install the Session Manager plugin for the AWS CLI, then try again.")},
	{regexp.MustCompile(`(?i)sso.*(expired|invalid|refresh)|Error when retrieving token from sso|ExpiredToken|token has expired|security token.*expired`),
		"Your AWS sign-in has expired.", func(h hintCtx) string { return "Run `" + h.withProfile("aws sso login") + "`, then try again." }},
	{regexp.MustCompile(`(?i)Unable to locate credentials|NoCredentialProviders|Could not load credentials|profile .* could not be found`),
		"Not signed in to AWS, or the profile does not exist.", func(h hintCtx) string {
			return "Check the profile name, or sign in with `" + h.withProfile("aws sso login") + "` or `aws configure`."
		}},
	{regexp.MustCompile(`(?i)could not connect to the endpoint URL|invalid region|region .*(not|isn't) (valid|supported)|Could not resolve host`),
		"AWS could not be reached in that region.", func(h hintCtx) string {
			return "Check the region (" + orDash(h.region) + ") and your network. The instance and the database must be in the region you chose."
		}},
	{regexp.MustCompile(`TargetNotConnected|is not connected`),
		"The instance is not connected to Session Manager.", text("Check the instance id and region, that the SSM agent runs on it, and that its role allows Systems Manager.")},
	{regexp.MustCompile(`(?i)AccessDenied|not authorized to perform|UnauthorizedOperation`),
		"Your AWS account is not allowed to do this.", text("Ask for ssm:StartSession on the instance (and rds-db:connect for IAM database login).")},
	{regexp.MustCompile(`(?i)az login|AADSTS|Interactive authentication is needed|not logged in|run 'az login'`),
		"Not signed in to Azure.", text("Run `az login`, then try again.")},
	{regexp.MustCompile(`(?i)tunneling.*(not enabled|disabled)|native client|requires.*Standard.*SKU`),
		"The Azure Bastion does not allow native client tunnels.", text("Use a Standard or Premium Bastion and enable Native client support (az network bastion update --enable-tunneling).")},
	{regexp.MustCompile(`(?i)ResourceNotFound|could not be found|ResourceGroupNotFound`),
		"Azure could not find the Bastion or the target.", text("Check the Bastion name, resource group, target and subscription.")},
	{regexp.MustCompile(`(?i)do not currently have an active account|gcloud auth login|Reauthentication (required|failed)`),
		"Not signed in to Google Cloud.", text("Run `gcloud auth login`, then try again.")},
	{regexp.MustCompile(`(?i)could not find default credentials|application-default login`),
		"Google Cloud application default credentials are missing.", text("Run `gcloud auth application-default login`, then try again.")},
	{regexp.MustCompile(`(?i)4033|4003|failed to connect to backend|not authorized|Permission .* denied|iap\.tunnelInstances`),
		"Google IAP refused the tunnel.", text("You need the IAP-secured Tunnel User role, and a firewall rule that allows 35.235.240.0/20 to the port.")},
	{regexp.MustCompile(`(?i)ConfigFileNotFound|config file.*(not found|invalid)|NotAuthenticated|InvalidKeyOrSignature|Could not find config file`),
		"Not signed in to Oracle Cloud, or the profile is wrong.", text("Run `oci setup config` (or `oci session authenticate`) and check the profile name.")},
	{regexp.MustCompile(`(?i)NotAuthorizedOrNotFound`),
		"Oracle Cloud cannot find the Bastion, or you may not use it.", text("Check the Bastion OCID, region and your policies.")},
}

func orDash(s string) string {
	if s == "" {
		return "default"
	}
	return s
}

// explain turns a CLI failure into a TUNNEL_FAILED error. output is what the tool
// printed; the last lines go into the detail, masked.
func explain(code errs.Code, label, output string, h hintCtx) *errs.Error {
	out := mask(output)
	for _, r := range rules {
		if r.re.MatchString(out) {
			return errs.New(code, r.msg).WithHint(r.hint(h)).WithDetail(tail(out, 6))
		}
	}
	return errs.Newf(code, "%s could not set this up.", label).
		WithHint("Run the same command in a terminal to see the full message, or open the tunnel log.").WithDetail(tail(out, 6))
}

type cliInfo struct{ what, hint string }

var missing = map[string]cliInfo{
	"aws":                    {"The AWS CLI was not found.", "Install the AWS CLI (https://docs.aws.amazon.com/cli/latest/userguide/getting-started-install.html), then try again."},
	"session-manager-plugin": {"The AWS Session Manager plugin is missing.", "Install the Session Manager plugin for the AWS CLI (https://docs.aws.amazon.com/systems-manager/latest/userguide/session-manager-working-with-install-plugin.html), then try again."},
	"az":                     {"The Azure CLI was not found.", "Install the Azure CLI (https://learn.microsoft.com/cli/azure/install-azure-cli), then try again."},
	"gcloud":                 {"The Google Cloud CLI was not found.", "Install the gcloud CLI (https://cloud.google.com/sdk/docs/install), then try again."},
	"cloud-sql-proxy":        {"The Cloud SQL Auth Proxy was not found.", "Install cloud-sql-proxy (https://cloud.google.com/sql/docs/postgres/sql-proxy), then try again."},
	"oci":                    {"The Oracle Cloud CLI was not found.", "Install the OCI CLI (https://docs.oracle.com/iaas/Content/API/SDKDocs/cliinstall.htm), then try again."},
}

func missingCLI(name string) *errs.Error {
	m, ok := missing[name]
	if !ok {
		m = cliInfo{fmt.Sprintf("%s was not found.", name), "Install it and make sure it is on your PATH."}
	}
	return errs.New(errs.TunnelFailed, m.what).WithHint(m.hint).WithDetail("PATH lookup failed for " + name)
}

var secretText = regexp.MustCompile(`(?i)((?:password|passwd|token|secret|signature|authorization|credential|X-Amz-[A-Za-z-]+|sessionid|StreamUrl)["'\s]*[=:]["'\s]*)[^\s"',&]+`)

// mask hides secrets that CLIs sometimes print.
func mask(s string) string { return secretText.ReplaceAllString(s, "${1}[masked]") }

func tail(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
