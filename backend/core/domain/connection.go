package domain

import (
	"strings"
	"time"
	"unicode"

	"github.com/codecollab-co/dbview/core/errs"
)

// AccessMode says what the app may do through a connection. The Guard enforces it.
type AccessMode string

// The three access modes.
const (
	ModeReadOnly AccessMode = "read-only"
	ModeAsk      AccessMode = "ask"
	ModeFull     AccessMode = "full"
)

// Valid reports whether m is one of the defined modes.
func (m AccessMode) Valid() bool {
	return m == ModeReadOnly || m == ModeAsk || m == ModeFull
}

// TLSMode follows the libpq sslmode names.
type TLSMode string

// The supported TLS modes.
const (
	TLSDisable    TLSMode = "disable"
	TLSPrefer     TLSMode = "prefer"
	TLSRequire    TLSMode = "require"
	TLSVerifyFull TLSMode = "verify-full"
)

// Valid reports whether m is one of the defined modes.
func (m TLSMode) Valid() bool {
	switch m {
	case TLSDisable, TLSPrefer, TLSRequire, TLSVerifyFull:
		return true
	}
	return false
}

// Connection is a saved database connection. It never holds the password: that
// lives in the secret store under SecretRef.
type Connection struct {
	ID          ConnectionID      `json:"id"`
	Name        string            `json:"name"`
	TypeID      string            `json:"typeId"`
	Color       string            `json:"color,omitempty"`
	Environment string            `json:"environment"`
	Mode        AccessMode        `json:"mode"`
	Host        string            `json:"host"`
	Port        int               `json:"port"`
	Database    string            `json:"database,omitempty"`
	User        string            `json:"user,omitempty"`
	SecretRef   string            `json:"secretRef,omitempty"`
	Options     map[string]string `json:"options,omitempty"`
	TLS         TLSMode           `json:"tls"`
	// GroupID and Position are the connection's place in the tree. The repository fills them on
	// read; Save leaves them alone (moving is MoveItems).
	GroupID   GroupID   `json:"groupId,omitempty"`
	Position  int       `json:"position"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Group is a folder of connections in the tree. Groups are flat.
type Group struct {
	ID        GroupID `json:"id"`
	Name      string  `json:"name"`
	Color     string  `json:"color,omitempty"`
	Collapsed bool    `json:"collapsed"`
	Position  int     `json:"position"`
}

// HasPassword reports whether a password is stored for the connection.
func (c Connection) HasPassword() bool { return c.SecretRef != "" }

// MaxNameLength is the longest connection name accepted.
const MaxNameLength = 100

// Validate checks the fields a user supplies. Every failure is INVALID_ARGUMENT
// naming the field, so adapters can point at it. fileBased is true for a
// database type that is a file: it needs a path in Database and has no server
// address, port or user.
func (c Connection) Validate(fileBased bool) error {
	bad := func(field, msg string) error {
		return errs.New(errs.InvalidArgument, msg).WithDetail("field: " + field)
	}
	if strings.TrimSpace(c.Name) == "" {
		return bad("name", "The connection needs a name.")
	}
	if len([]rune(c.Name)) > MaxNameLength {
		return bad("name", "The connection name is too long.")
	}
	if strings.IndexFunc(c.Name, unicode.IsControl) >= 0 {
		return bad("name", "The connection name contains control characters.")
	}
	if c.TypeID == "" {
		return bad("typeId", "The connection needs a database type.")
	}
	if fileBased {
		if strings.TrimSpace(c.Database) == "" {
			return bad("database", "The connection needs the path of the database file.")
		}
		if c.Host != "" || c.Port != 0 || c.User != "" {
			return bad("host", "A database file has no host, port or user.")
		}
	} else {
		if strings.TrimSpace(c.Host) == "" {
			return bad("host", "The connection needs a host.")
		}
		if c.Port < 1 || c.Port > 65535 {
			return bad("port", "The port must be between 1 and 65535.")
		}
	}
	if !c.Mode.Valid() {
		return bad("mode", "The mode must be read-only, ask or full.")
	}
	if !c.TLS.Valid() {
		return bad("tls", "The TLS mode must be disable, prefer, require or verify-full.")
	}
	if strings.TrimSpace(c.Environment) == "" {
		return bad("environment", "The connection needs an environment label.")
	}
	return nil
}
