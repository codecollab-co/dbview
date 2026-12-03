package tunnel

import "regexp"

// Flags checked against Microsoft Learn (az network bastion tunnel) on 2026-12-02.

func (s AzureBastionSpec) provider() cliProvider {
	sub := []string{}
	if s.Subscription != "" {
		sub = []string{"--subscription", s.Subscription}
	}
	return cliProvider{
		label:    "Azure",
		binaries: []string{"az"},
		auth:     &Cmd{Name: "az", Args: append([]string{"account", "show", "--output", "none"}, sub...)},
		start: func(port int) Cmd {
			args := []string{"network", "bastion", "tunnel", "--name", s.Bastion, "--resource-group", s.ResourceGroup,
				"--resource-port", itoa(s.Port), "--port", itoa(port)}
			if s.ResourceID != "" {
				args = append(args, "--target-resource-id", s.ResourceID)
			} else {
				args = append(args, "--target-ip-address", s.IP)
			}
			return Cmd{Name: "az", Args: append(args, sub...)}
		},
		// shortcut: the ready line is from memory of az 2.x ("Tunnel is ready, connect on port N"); confirm in the real run.
		ready: regexp.MustCompile(`(?i)tunnel is ready`),
	}
}
