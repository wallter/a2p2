// Package node is what a machine does: rooms and their logs, join and invites,
// pull and scheduling, delivery to agents, and files.
//
// Its main types are Machine, Rooms, Joiner, JoinServer, Exchange, Scheduler
// and Surface. It knows nothing of HTTP, TLS or MCP and reaches other machines
// only through the transports of package wire: PullTransport, JoinTransport,
// FileTransport and DialBackTransport, and Prober for net check.
//
// Time: Machine.now is the clock, which may be wrong and only hides text.
// Whatever deletes takes Machine.SteadyTime.
//
// Never: take a requester's identity from a field of a request, or mark mail
// seen for a hook, a summary or a thread view.
package node
