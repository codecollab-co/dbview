// Package contract holds the version of the call contract shared by the UI,
// CLI, MCP server and runtime socket.
//
// Additive changes (new optional fields, new methods) keep the version.
// Removals or changes of meaning bump it. See _design_docs/03-backend-api.md.
package contract

// Version is the current contract version.
const Version = 1
