package tunnel

import (
	"path/filepath"
	"strconv"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/errs"
)

// SSHAuth is how an SSH login proves who you are.
type SSHAuth string

// The SSH login methods.
const (
	SSHPassword SSHAuth = "password"
	SSHKey      SSHAuth = "key"
	SSHAgent    SSHAuth = "agent"
)

// SSHSpec is a tunnel through an SSH server (bastion) that can reach Target.
type SSHSpec struct {
	Target  // the database, as the SSH server sees it
	SSHHost string
	SSHPort int
	User    string
	Auth    SSHAuth
	// KeyFile is a private key (SSHKey). Secret is the password (SSHPassword) or the key's passphrase (SSHKey).
	KeyFile string
	Secret  domain.Secret
	// KnownHosts is the known_hosts file that is checked and extended on first trust.
	KnownHosts string
}

func (SSHSpec) kind() string { return "ssh" }

// AWSSSMSpec forwards through AWS Systems Manager Session Manager to Target, as seen from Instance.
type AWSSSMSpec struct {
	Target
	Instance, Profile, Region string
}

func (AWSSSMSpec) kind() string { return "aws-ssm" }

// AzureBastionSpec forwards through an Azure Bastion to a VM (ResourceID or IP) on port Target.Port.
type AzureBastionSpec struct {
	Target
	Bastion, ResourceGroup, Subscription string
	ResourceID, IP                       string // exactly one is set
}

func (AzureBastionSpec) kind() string { return "azure-bastion" }

// GCPIAPSpec forwards through Identity-Aware Proxy to a port of a VM. IAP reaches the VM itself,
// so Target.Host is ignored; Target.Port is the VM's port.
type GCPIAPSpec struct {
	Target
	Instance, Zone, Project string
}

func (GCPIAPSpec) kind() string { return "gcp-iap" }

// GCPCloudSQLSpec runs the Cloud SQL Auth Proxy for one instance. Target is ignored: the proxy knows the instance.
type GCPCloudSQLSpec struct {
	Target
	InstanceConnectionName string // project:region:instance
	PrivateIP, IAMAuth     bool
}

func (GCPCloudSQLSpec) kind() string { return "gcp-cloudsql" }

// OCIBastionSpec creates an OCI Bastion port-forwarding session to Target.Host (a private IP) and
// connects to it over SSH with PrivateKeyFile (Secret is its passphrase).
type OCIBastionSpec struct {
	Target
	BastionID, Profile, Region    string
	PublicKeyFile, PrivateKeyFile string
	TTLSeconds                    int
	// BastionAddr is host:port of the bastion SSH endpoint; empty means host.bastion.<region>.oci.oraclecloud.com:22.
	BastionAddr string
	Secret      domain.Secret
	KnownHosts  string
}

func (OCIBastionSpec) kind() string { return "oci-bastion" }

// ParseSettings builds a Spec from connection settings (the options after the
// "tunnel." prefix) for a database at host:port. A bad or missing setting is
// INVALID_ARGUMENT naming the option.
func ParseSettings(settings map[string]string, secret domain.Secret, host string, port int, knownHosts string) (Spec, error) {
	var bad error
	get := func(key string) string { return strings.TrimSpace(settings[key]) }
	need := func(key string) string {
		v := get(key)
		if v == "" && bad == nil {
			bad = errs.Newf(errs.InvalidArgument, "The tunnel needs a value for %s.", key).WithDetail("field: tunnel." + key)
		}
		return v
	}
	num := func(key string, def int) int {
		v := get(key)
		if v == "" {
			return def
		}
		n, err := strconv.Atoi(v)
		if (err != nil || n < 1 || n > 65535) && bad == nil {
			bad = errs.Newf(errs.InvalidArgument, "%s must be a number from 1 to 65535.", key).WithDetail("field: tunnel." + key)
		}
		return n
	}
	t := Target{Host: host, Port: port}
	var spec Spec
	switch kind := get("kind"); kind {
	case "ssh":
		s := SSHSpec{Target: t, SSHHost: need("ssh.host"), SSHPort: num("ssh.port", 22), User: need("ssh.user"),
			Auth: SSHAuth(get("ssh.auth")), KeyFile: get("ssh.keyFile"), Secret: secret, KnownHosts: orDefault(get("ssh.knownHosts"), knownHosts)}
		switch s.Auth {
		case SSHPassword, SSHAgent:
		case SSHKey:
			s.KeyFile = need("ssh.keyFile")
		default:
			if bad == nil {
				bad = errs.New(errs.InvalidArgument, "The SSH login must be password, key or agent.").WithDetail("field: tunnel.ssh.auth")
			}
		}
		spec = s
	case "aws-ssm":
		spec = AWSSSMSpec{Target: t, Instance: need("aws.instance"), Profile: get("aws.profile"), Region: get("aws.region")}
	case "azure-bastion":
		s := AzureBastionSpec{Target: t, Bastion: need("azure.bastion"), ResourceGroup: need("azure.resourceGroup"),
			Subscription: get("azure.subscription"), ResourceID: get("azure.targetResourceId"), IP: get("azure.targetIp")}
		if (s.ResourceID == "") == (s.IP == "") && bad == nil {
			bad = errs.New(errs.InvalidArgument, "Give the target VM as a resource id or an IP address, not both.").WithDetail("field: tunnel.azure.targetResourceId")
		}
		spec = s
	case "gcp-iap":
		spec = GCPIAPSpec{Target: Target{Host: host, Port: num("gcp.instancePort", port)}, Instance: need("gcp.instance"), Zone: need("gcp.zone"), Project: get("gcp.project")}
	case "gcp-cloudsql":
		spec = GCPCloudSQLSpec{Target: t, InstanceConnectionName: need("gcp.instanceConnectionName"), PrivateIP: get("gcp.privateIp") == "true", IAMAuth: get("gcp.iamAuth") == "true"}
	case "oci-bastion":
		spec = OCIBastionSpec{Target: t, BastionID: need("oci.bastionId"), Profile: get("oci.profile"), Region: need("oci.region"),
			PublicKeyFile: need("oci.publicKeyFile"), PrivateKeyFile: need("oci.privateKeyFile"), TTLSeconds: num("oci.ttlSeconds", 3600), BastionAddr: get("oci.bastionAddr"),
			Secret: secret, KnownHosts: orDefault(get("oci.knownHosts"), knownHosts)}
	default:
		return nil, errs.Newf(errs.InvalidArgument, "Unknown tunnel kind %q.", kind).
			WithHint("Use ssh, aws-ssm, azure-bastion, gcp-iap, gcp-cloudsql or oci-bastion.").WithDetail("field: tunnel.kind")
	}
	if bad != nil {
		return nil, bad
	}
	return spec, nil
}

func orDefault(v, def string) string {
	if v != "" {
		return v
	}
	return def
}

// expandHome turns a leading ~ into the home folder.
func expandHome(p, home string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		return filepath.Join(home, p[1:])
	}
	return p
}
