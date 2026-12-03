package ddl

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/codecollab-co/dbview/core/domain"
	"github.com/codecollab-co/dbview/core/guard"
	"github.com/codecollab-co/dbview/driver"
)

// Risk levels and codes of a Risk.
const (
	LevelInfo        = "info"
	LevelWarning     = "warning"
	LevelDestructive = "destructive"

	RiskDataLoss        = "data_loss"
	RiskIrreversible    = "irreversible"
	RiskLock            = "lock"
	RiskRewrite         = "rewrite"
	RiskLongRunning     = "long_running"
	RiskMayFail         = "may_fail"
	RiskNotTransactions = "not_transactional"
	RiskDependency      = "dependency"
	RiskBreaking        = "breaking"
)

// Risk is one thing a person should know before a step runs.
type Risk struct {
	Level string `json:"level"`
	Code  string `json:"code"`
	Text  string `json:"text"`
}

// Step is one statement of a plan: the exact SQL that runs, why, and what it risks.
type Step struct {
	SQL     string `json:"sql"`
	Purpose string `json:"purpose"`
	// Kind is the Guard's judgement of the statement: read for transaction control, ddl, admin or write.
	Kind  guard.Kind `json:"kind"`
	Risks []Risk     `json:"risks,omitempty"`
	// Check marks a statement that must return no rows (PRAGMA foreign_key_check); a row fails the step.
	Check bool `json:"check,omitempty"`
	// Passthrough marks user-written SQL (a routine body) that may hold more than one statement.
	Passthrough bool `json:"passthrough,omitempty"`
}

func (s Step) destructive() bool {
	for _, r := range s.Risks {
		if r.Level == LevelDestructive {
			return true
		}
	}
	return false
}

func risk(level, code, text string) Risk { return Risk{Level: level, Code: code, Text: text} }

// Approval is what the Guard says about running the whole plan on this connection.
type Approval struct {
	// Verdict is allow, needs-approval or block.
	Verdict guard.Verdict `json:"verdict"`
	Reason  string        `json:"reason,omitempty"`
	// Code is the error code Apply returns when the verdict is block.
	Code string `json:"code,omitempty"`
}

// Plan is the list of statements a Spec comes to, with the risk notes. Nothing has run.
type Plan struct {
	Action     Action            `json:"action"`
	Connection string            `json:"connection"`
	Database   string            `json:"database,omitempty"`
	Schema     string            `json:"schema,omitempty"`
	Dialect    domain.Dialect    `json:"dialect"`
	Server     driver.ServerInfo `json:"server"`
	Steps      []Step            `json:"steps"`
	// Transactional says the steps run inside one transaction, so a failure leaves nothing behind.
	Transactional bool `json:"transactional"`
	// Empty means the database already matches: there is nothing to run.
	Empty        bool         `json:"empty"`
	Destructive  bool         `json:"destructive"`
	Warnings     []string     `json:"warnings,omitempty"`
	Dependencies []Dependency `json:"dependencies,omitempty"`
	Approval     Approval     `json:"approval"`
	// Fingerprint identifies the exact statements. Apply refuses a plan whose fingerprint differs from the one reviewed.
	Fingerprint string `json:"fingerprint"`
}

// fingerprint hashes the connection, the target and every statement, in order.
func fingerprint(p Plan) string {
	h := sha256.New()
	h.Write([]byte(p.Connection + "\x00" + p.Database + "\x00" + p.Schema + "\x00" + string(p.Action) + "\x00" + strconv.FormatBool(p.Transactional)))
	for _, s := range p.Steps {
		h.Write([]byte("\x00" + s.SQL))
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// serverVersion reads "8.0.36", "PostgreSQL 16.2 on ..." or "10.11.6-MariaDB-ubu2204" into major and minor.
func serverVersion(v string) (major, minor int) {
	var nums []int
	cur, in := 0, false
	for _, r := range v + " " {
		if r >= '0' && r <= '9' {
			cur, in = cur*10+int(r-'0'), true
			continue
		}
		if in {
			nums = append(nums, cur)
			cur, in = 0, false
		}
		if len(nums) == 2 || r != '.' && len(nums) > 0 {
			break
		}
	}
	if len(nums) > 0 {
		major = nums[0]
	}
	if len(nums) > 1 {
		minor = nums[1]
	}
	return major, minor
}

// atLeast reports whether the server is at least major.minor.
func atLeast(info driver.ServerInfo, major, minor int) bool {
	a, b := serverVersion(info.Version)
	return a > major || a == major && b >= minor
}

func joinNames(xs []string) string { return strings.Join(xs, ", ") }
