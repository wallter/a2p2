package main

const filesHelp = `Files in room messages

Send and fetch
  a2p2 send --room ROOM --file /absolute/path "message text"
  You can repeat --file and use it with a2p2 reply as well. Review requests
  for approval with a2p2 confirm at a terminal.
  Read the message with a2p2 inbox or a2p2 history, then run the a2p2 fetch
  command printed with the attachment. Fetch verifies the file and prints
  the path of a local copy.

Manage usage
  a2p2 status --all shows held bytes and budgets for this machine and its rooms.
  Held bytes include reserved downloads, staged sends and local fetch copies.
  a2p2 room files ROOM shows the room's file settings here.
  To limit future transfers, change keep to carry with a2p2 room files ROOM carry.
  Carry fetches on a member's request. Off stops carrying files for members
  and still allows explicit fetches. Changing modes leaves existing bytes in place.

Recover space
  Review pending sends with a2p2 confirm. Decline an unneeded send with
  a2p2 confirm ID --decline to release its staging space after cleanup.
  a2p2 cleans up files when their messages expire, are withdrawn, or are
  replaced without those attachments. A replacement or withdrawal changes
  the message for the room. Leave managed files in the a2p2 state directory
  for automatic cleanup.
`
