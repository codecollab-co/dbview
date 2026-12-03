package cli

import (
	"strings"

	"github.com/spf13/cobra"
)

// examples are the Examples section of commands whose definition has none of its own, by command path.
// A command that sets Example itself keeps it. A test fails for a runnable command with neither.
var examples = map[string]string{
	"ai ask":              "  dbview ai ask \"orders per month for 2026\" --connection pg --intent text_to_sql\n  dbview ai ask \"why is this slow\" --connection pg --intent optimize_sql --sql \"select * from orders\"",
	"ai providers add":    "  printf '%s' \"$ANTHROPIC_API_KEY\" | dbview ai providers add --name claude --kind anthropic --key-stdin\n  dbview ai providers add --name local --kind openai-compatible --base-url http://localhost:11434/v1 --model llama3 --local",
	"ai providers delete": "  dbview ai providers delete claude",
	"ai providers list":   "  dbview ai providers list --json",
	"ai providers test":   "  dbview ai providers test claude",
	"approvals approve":   "  dbview approvals list\n  dbview approvals approve 018f... --yes",
	"approvals list":      "  dbview approvals list\n  dbview approvals list --status all --limit 20 --json",
	"approvals reject":    "  dbview approvals reject 018f...",
	"connections export":  "  dbview connections export --file connections.json\n  dbview connections export pg mysql_dev --file two.json",
	"connections get":     "  dbview connections get pg --json",
	"connections import":  "  dbview connections import --file connections.json --dry-run\n  dbview connections import --file connections.json --on-conflict rename --yes",
	"connections update":  "  dbview connections update pg --env prod --mode ask --yes\n  printf '%s' \"$NEW_PW\" | dbview connections update pg --password-stdin\n  dbview connections update pg --host new.example --dry-run",
	"history list":        "  dbview history list --connection pg --limit 20 --json",
	"logs":                "  dbview logs\n  dbview logs app -n 50\n  dbview logs --follow",
	"mcp config":          "  dbview mcp config --client claude-code\n  dbview mcp config --client generic --transport http",
	"mcp disable":         "  dbview mcp disable",
	"mcp enable":          "  dbview mcp enable\n  dbview mcp enable --reset-token",
	"mcp policy":          "  dbview mcp policy pg\n  dbview mcp policy pg read",
	"mcp serve":           "  dbview mcp serve --stdio\n  dbview mcp serve --http 127.0.0.1:8765",
	"mcp status":          "  dbview mcp status --json",
	"mcp tools":           "  dbview mcp tools",
	"queries delete":      "  dbview queries delete monthly-report --dry-run\n  dbview queries delete monthly-report --yes",
	"queries get":         "  dbview queries get monthly-report",
	"queries list":        "  dbview queries list --connection pg --json",
	"queries save":        "  dbview queries save --name monthly-report --sql \"select date_trunc('month', at), count(*) from orders group by 1\" --folder reports\n  dbview queries save --name big --file report.sql --connection pg --overwrite",
	"runtime start":       "  dbview runtime start\n  dbview runtime start --idle-timeout 2h",
	"runtime status":      "  dbview runtime status --json",
	"runtime stop":        "  dbview runtime stop",
	"settings get":        "  dbview settings get\n  dbview settings get query.limit",
	"settings set":        "  dbview settings set query.limit 500\n  dbview settings set query.timeout 30s",
	"settings unset":      "  dbview settings unset query.limit",
	"skill install":       "  dbview skill install --client claude-code\n  dbview skill install --dir ~/skills --dry-run",
	"skill status":        "  dbview skill status --json",
	"skill uninstall":     "  dbview skill uninstall --client codex --dry-run",
	"skill update":        "  dbview skill update --client claude-code",
	"sql count":           "  dbview sql count pg --sql \"select * from orders where status = 'open'\"",
	"sql explain":         "  dbview sql explain pg --sql \"select * from orders where id = 1\"\n  dbview sql explain pg --sql \"select * from orders\" --analyze",
	"sql format":          "  dbview sql format --sql \"select a,b from t where x=1\" --dialect postgres",
	"status":              "  dbview status\n  dbview status --json",
	"types":               "  dbview types --json",
	"version":             "  dbview version\n  dbview -v --json",
}

// applyExamples fills in the Example of every command that has none.
func applyExamples(root *cobra.Command) {
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		if c.Example == "" {
			c.Example = examples[strings.TrimPrefix(c.CommandPath(), root.Name()+" ")]
		}
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(root)
}
