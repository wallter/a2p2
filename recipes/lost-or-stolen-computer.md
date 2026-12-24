# Lost or stolen computer

Whoever has the computer, or a copy of its `~/.a2p2`, has its key and every
message it stored: neither is encrypted on disk. Removing it stops what it
gets next. It recalls nothing, and there is no key rotation.

## Remove it from every room

A machine is removed room by room. On an admin's computer, `a2p2 status`
lists the rooms. In each one, find the lost machine's id and ask to remove
it, then approve the request the command prints:

```sh
a2p2 room list ROOM
a2p2 room remove ROOM MACHINE
a2p2 confirm ID
```

Removing a member takes one admin. Removing an admin takes two: the second
admin runs `a2p2 confirm` on their computer and approves the same removal.
Check with `a2p2 room list ROOM` on both.

Do it soon. Until a member has heard of the removal it may still send the
removed machine new messages. A stolen admin key can add machines and remove
members until the removal is complete, and afterwards, if a member passes
its entries on, it can still remove each member it knew of, once.

## When a room cannot remove it

With one admin, or with two when an admin is lost, the key cannot be
retired. Make a new room, invite the computers you keep, and have each one
leave the old room:

```sh
a2p2 room create NEWROOM
a2p2 invite NEWROOM
a2p2 join
a2p2 confirm
a2p2 room leave ROOM
```

`join` runs on the invited computer and takes the invite; `confirm` runs
where it was made. Three admins (`invite --admin`) avoid this.

## Replace a key on purpose

For a computer you still hold whose key may have been copied. Stop the
daemon and move the old home aside; the next command makes a new key.

```sh
a2p2 stop
mv ~/.a2p2 ~/.a2p2.old
```

Then, for each room, run `a2p2 invite ROOM` on an admin's computer (add
`--admin` if it was an admin), `a2p2 join` here and `a2p2 confirm` there, and
remove the old machine as above. A second admin also confirms a new admin.
The new home has no rooms, read marks or settings (`join` asks about
networking). Delete `~/.a2p2.old` when done: it holds the old key.
