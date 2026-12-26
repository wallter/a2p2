# Two computers with no direct connection: through an SSH server

Use it when neither computer can reach the other, and both can reach a third
one, R, over SSH. A forwards a port of R back to itself; B connects to that
port. a2p2's TLS runs from B to A, so R carries the bytes and cannot read
them. a2p2 does not run on R.

`R_IP` below is an address of R that B can reach, written as numbers.

## On R, once

In `/etc/ssh/sshd_config`, then restart the SSH server:

```text
AllowTcpForwarding yes
GatewayPorts clientspecified
```

Open TCP 7423 on R's firewall. This port is open to whoever reaches R; only
room members can fetch messages.

## On A, the computer with the room

1. Give out R's address. Put this in `config.json` in the a2p2 home
   (`~/.a2p2`), then run `a2p2 stop` so that it is read:

   ```text
   {"advertise": ["R_IP:7423"]}
   ```

2. Run `a2p2 net on 127.0.0.1:7423` and type `yes`: only the tunnel reaches A.
3. Keep the tunnel up, in its own terminal or a user service:

   ```sh
   while :; do
     ssh -N -o ExitOnForwardFailure=yes -o ServerAliveInterval=30 \
       -R 0.0.0.0:7423:127.0.0.1:7423 USER@R_IP
     sleep 10; done
   ```

## Connect

Then as usual: `a2p2 invite ROOM` on A, `a2p2 join` on B, then yes on A, where
`invite` waits.
`a2p2 net check` on B says whether A answers.

## Limits

- While the tunnel is down, messages wait and arrive when it is back.
- "not an a2p2 machine: EOF" from the check means the tunnel is up and a2p2
  on A is not running: run a2p2 status there.
- If SSH says that the port forwarding failed, R still holds the old
  tunnel or another program has the port. Wait, or set `ClientAliveInterval 30`
  in R's SSH server settings.
- To A every member comes from one address, so they share one connection
  limit. For more than a few computers use a
  [hub](../docs/INSTALL.md#hub-deployment).
