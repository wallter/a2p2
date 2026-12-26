// Package mcpshim is the stdio MCP server an agent's harness starts
// (a2p2 mcp). Each tool call becomes a call to the daemon's local API. See
// docs/design/06d-tools.md.
//
// Interface: Run, with Opts. It starts a daemon that is stopped, and goes over to
// the a2p2 now installed when the daemon was upgraded, in the same process and
// session (HandoverFormat). CheckExample is for the examples in the docs.
//
// Never: write anything but MCP to stdout, log a message body, or mark mail
// seen before the answer that shows it is made.
package mcpshim
