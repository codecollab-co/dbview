package mcp

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/codecollab-co/dbview/core/errs"
)

// Client names the tools `mcp config` can write a config for.
const (
	ClientClaudeCode = "claude-code"
	ClientCodex      = "codex"
	ClientGeneric    = "generic"
)

// ConfigRequest says which client and transport to write for.
type ConfigRequest struct {
	Client    string
	Transport string // "stdio" or "http"
	Command   string // the dbview binary, default "dbview"
	URL       string // http only
	Token     string // http only
}

// Config is a ready-to-paste client configuration.
type Config struct {
	Client     string   `json:"client"`
	Transport  string   `json:"transport"`
	File       string   `json:"file"` // where the text goes
	Text       string   `json:"text"`
	AddCommand string   `json:"addCommand,omitempty"` // a one-line alternative, when the client has one
	Secret     bool     `json:"secret"`               // the text contains the token
	Notes      []string `json:"notes,omitempty"`
}

// ClientConfig renders the configuration. The HTTP form for most clients holds
// the token, so Secret is true and callers must warn the reader.
func ClientConfig(r ConfigRequest) (Config, error) {
	if r.Command == "" {
		r.Command = "dbview"
	}
	if r.Transport != "stdio" && r.Transport != "http" {
		return Config{}, errs.New(errs.InvalidArgument, "The transport must be stdio or http.").WithDetail("field: transport")
	}
	if r.Transport == "http" && (r.URL == "" || r.Token == "") {
		return Config{}, errs.New(errs.InvalidArgument, "The HTTP form needs the URL and the token.")
	}
	stdioArgs := []string{"mcp", "serve", "--stdio"}
	c := Config{Client: r.Client, Transport: r.Transport, Secret: r.Transport == "http" && r.Client != ClientCodex}

	switch r.Client {
	case ClientClaudeCode, ClientGeneric:
		entry := map[string]any{"command": r.Command, "args": stdioArgs}
		if r.Transport == "http" {
			entry = map[string]any{"type": "http", "url": r.URL, "headers": map[string]string{"Authorization": "Bearer " + r.Token}}
		}
		raw, _ := json.MarshalIndent(map[string]any{"mcpServers": map[string]any{"dbview": entry}}, "", "  ")
		c.Text, c.File = string(raw), ".mcp.json"
		if r.Client == ClientClaudeCode {
			if r.Transport == "stdio" {
				c.AddCommand = fmt.Sprintf("claude mcp add --transport stdio dbview -- %s %s", r.Command, strings.Join(stdioArgs, " "))
			} else {
				c.AddCommand = fmt.Sprintf("claude mcp add --transport http dbview %s --header %q", r.URL, "Authorization: Bearer "+r.Token)
			}
		}
	case ClientCodex:
		c.File = "~/.codex/config.toml"
		if r.Transport == "stdio" {
			c.Text = fmt.Sprintf("[mcp_servers.dbview]\ncommand = %q\nargs = [%q, %q, %q]\n", r.Command, stdioArgs[0], stdioArgs[1], stdioArgs[2])
		} else {
			c.Text = fmt.Sprintf("[mcp_servers.dbview]\nurl = %q\nbearer_token_env_var = \"DBVIEW_MCP_TOKEN\"\n", r.URL)
			c.Notes = append(c.Notes, "Set DBVIEW_MCP_TOKEN in the environment Codex starts from; the token is not written to the file.")
		}
	default:
		return Config{}, errs.New(errs.InvalidArgument, "The client must be claude-code, codex or generic.").WithDetail("field: client")
	}
	return c, nil
}
