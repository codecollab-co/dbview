package tunnel

import (
	"encoding/json"
	"regexp"
)

// Flags checked against AWS docs on 2026-12-02; see _architecture_docs/07-tunnel-architecture.md.

func (s AWSSSMSpec) provider() cliProvider {
	global := []string{}
	if s.Profile != "" {
		global = append(global, "--profile", s.Profile)
	}
	if s.Region != "" {
		global = append(global, "--region", s.Region)
	}
	return cliProvider{
		label:    "AWS",
		binaries: []string{"aws", "session-manager-plugin"},
		hints:    hintCtx{profile: s.Profile, region: s.Region},
		auth:     &Cmd{Name: "aws", Args: append([]string{"sts", "get-caller-identity", "--output", "json"}, global...)},
		start: func(port int) Cmd {
			// json.Marshal quotes the host safely; the document forwards to a host the instance can reach.
			params, _ := json.Marshal(map[string][]string{"host": {s.Host}, "portNumber": {itoa(s.Port)}, "localPortNumber": {itoa(port)}})
			args := []string{"ssm", "start-session", "--target", s.Instance,
				"--document-name", "AWS-StartPortForwardingSessionToRemoteHost", "--parameters", string(params)}
			return Cmd{Name: "aws", Args: append(args, global...)}
		},
		ready: regexp.MustCompile(`Waiting for connections`),
	}
}
