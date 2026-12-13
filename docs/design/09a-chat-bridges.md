## 9a. Programs beside the daemon: chat bridges

The chat bridges ([BRIDGES.md](../BRIDGES.md), D94) are separate programs in
the nested module `bridges/`, not part of the daemon. The personal Slack
bridge uses only this daemon's local API, through its own client that
allows five routes (`register`, `alerts`, `thread`, `send`, `status`) and
refuses every other before dialing. It holds the person's authority as any
program of theirs does: the route list is a limit it keeps, not one the
daemon enforces (a scoped local credential would be; BRIDGES 4.7). The
daemon's behaviour does not change for it, except through the two core
changes it needs, `client_ref` on `send` and relay labels, which carry
their own decisions.

