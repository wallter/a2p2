// Package mcpshim is the stdio MCP server an agent's harness starts
// (a2p2 mcp). Each tool call becomes a call to the daemon's local API; Run is
// the entry point. See docs/design/06d-tools.md.
//
// Never: write anything but MCP to stdout, log a message body, or mark mail
// seen before the answer that shows it is made.
package mcpshim
