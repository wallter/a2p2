// Package node is what a machine does: rooms and their logs, join and invites,
// pull and scheduling, delivery to agents, files and secrets.
//
// Its main types are Machine, Rooms, Joiner, JoinServer, Exchange, Scheduler
// and Surface. It knows nothing of HTTP, TLS or MCP and reaches other machines
// only through PullTransport and JoinTransport.
//
// Never: take a requester's identity from a field of a request, or mark mail
// seen for a hook, a summary or a thread view.
package node
