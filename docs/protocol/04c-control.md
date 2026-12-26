## 4c. Remote control between computers

`POST /p/v3/control` over the peer link (section 0) carries what a person
does on one of their computers from another (D231). The computer that is
controlled answers; whether it allows anything is its own decision. The
caller is the key the connection proved, never a field. A computer that
shares no room now gets 403.

### 4c.1 A call

One HTTP/2 request is one call:

```json
{"op":"history","args":{"room":"r_…"},"key":"…"}
```

answered 200 with either a result or an error:

```json
{"result":{…}}
{"error":"this computer allows no remote control","code":"not_allowed"}
```

| Field | Meaning |
|---|---|
| `op`, `args` | the operation and its own fields; a field beside these three is refused (`bad_request`) |
| `key` | of a write: the same key again gives the same result, and the write is done once |
| `code` | `not_allowed`, `unknown_op`, `bad_request`, `too_big` or `failed`; `error` is for a person |

The status line is sent before the operation runs. A caller that has none
after 8 seconds takes the connection for dead and closes it. A stream that
ends without a whole reply is no reply: the operation may have been done, so
the caller may send it again only with its `key`. a2p2 never does so by itself.

| Status | Caller |
|---|---|
| 404 | the other computer runs an a2p2 before v0.23.0: it needs an update |
| 403 | no shared room there |
| 429, 503 | busy; a limit below |

### 4c.2 Two directions, one handler

- **Dialled.** The caller dials an address of the other computer, by the
  rules of section 0 for addresses. The connection is its own, apart from
  that of the pulls, and closes after 2 minutes without a call.
- **Link.** The controlled computer may only connect out. It dials each
  computer that has a permission from it, with ALPN `http/1.1`, and sends

  ```http
  POST /p/v3/control HTTP/1.1
  Host: a2p2
  Connection: Upgrade
  Upgrade: a2p2-link
  Content-Length: 0
  ```

  After `101 Switching Protocols` the roles turn round: the computer that
  accepted the connection speaks HTTP/2 as the client, inside the same TLS, and
  the calls of 4c.1 go to the one that dialled.

A caller uses the link if it holds one and dials otherwise; one call never
takes both ways. A new link of a computer replaces its older one. Opening a
link gives the one that opens it no right.

### 4c.3 Timing and limits

| Item | Value |
|---|---|
| Request, reply | 128 KiB, 1 MiB; more is `too_big` |
| Calls answered at a time | 8 of one computer, 32 in all; 20 per s of one, burst 40. A caller has 6 on their way and lets the others wait |
| Links held | one of each computer, 64 in all with those being opened; they count as inbound connections (4.6) |
| To work out an answer | 10 s, cut off after 20 s in any case; a whole call 45 s. The page and the phone give a call 30 s, and a `status` 10 s |
| Data on its way on one connection | 128 KiB, so that a big reply stands in front of nothing for long |
| Ping of an idle link | every 30 s from the caller, closed without an answer in 5 s; the other side pings after 40 s of silence |
| Opening a link again | after 1 s, doubling to 15 s while the other does not answer, and to 1 min once it has not for an hour; to 10 min while it answers but takes no link; at once after a change of the network or of the permissions |

These limits are apart from those of pulls, joins and files.
