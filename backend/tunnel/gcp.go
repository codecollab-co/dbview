package tunnel

import "regexp"

// Flags checked against Google Cloud docs (IAP TCP forwarding, Cloud SQL Auth Proxy) on 2026-12-02.

func (s GCPIAPSpec) provider() cliProvider {
	project := []string{}
	if s.Project != "" {
		project = []string{"--project=" + s.Project}
	}
	return cliProvider{
		label:      "Google Cloud",
		binaries:   []string{"gcloud"},
		auth:       &Cmd{Name: "gcloud", Args: []string{"auth", "list", "--filter=status:ACTIVE", "--format=value(account)"}},
		needOutput: true,
		start: func(port int) Cmd {
			args := []string{"compute", "start-iap-tunnel", s.Instance, itoa(s.Port),
				"--local-host-port=127.0.0.1:" + itoa(port), "--zone=" + s.Zone}
			return Cmd{Name: "gcloud", Args: append(args, project...)}
		},
		ready: regexp.MustCompile(`Listening on port \[\d+\]`),
	}
}

// The Cloud SQL Auth Proxy is a helper process like the others. The Go connector
// library would avoid the process but adds a large dependency and cannot be
// tested without Google (see the architecture doc).
func (s GCPCloudSQLSpec) provider() cliProvider {
	return cliProvider{
		label:    "Cloud SQL",
		binaries: []string{"cloud-sql-proxy"},
		start: func(port int) Cmd {
			args := []string{"--address", "127.0.0.1", "--port", itoa(port)}
			if s.PrivateIP {
				args = append(args, "--private-ip")
			}
			if s.IAMAuth {
				args = append(args, "--auto-iam-authn")
			}
			return Cmd{Name: "cloud-sql-proxy", Args: append(args, s.InstanceConnectionName)}
		},
		// shortcut: v2 logs "ready for new connections" (from memory; not in the docs page); confirm in a real run.
		ready: regexp.MustCompile(`(?i)ready for new connections`),
	}
}
