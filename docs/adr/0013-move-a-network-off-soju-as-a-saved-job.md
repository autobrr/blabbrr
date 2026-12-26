# Move a network off soju as a saved job

Only one of the two can hold the nick, so a move from soju to a direct connection has a gap. soju has to let go before blabbrr can connect. A stop, a lost answer or a refusal in that gap must not leave the network on both sides or on neither, and no message may be lost. The person asks once and does not have to stay.

So a move is one saved job for each network. Before each action outside blabbrr, the database already says what is about to happen. After a stop, the job reads that, asks soju what is true and continues.

| State | What happens | After a failure |
|---|---|---|
| waiting | Its old messages arrive first, if the person asked for them | failed |
| checking | Reads the channel modes in soju, tests the server, certificate and login, fetches what soju never sent | failed |
| pausing | Messages wait from here. blabbrr hears everything soju still had to send, then pauses the network | returning |
| fetching | Fetches once more from the chats that soju saved to since the check, because soju can save a message after the last one it sent | returning |
| connecting | Connects directly and joins the channels | returning |
| returning | Turns the network on again in soju, if blabbrr was the one to pause it | failed |

It ends as moved or failed. One transaction saves the direct settings and moved together, so the database always names one side. Signed in with the right nick counts as moved. Channels that refuse are listed with the reason and what they need, and never undo the move.

## Considered Options

- **Connect directly first and pause soju afterwards.** The nick is taken, so blabbrr would join under another one, and everyone in the channels would see both.
- **Keep both connections until the direct one is complete.** Networks limit connections, and every message in the overlap would arrive twice under two different IDs.
- **Give up on the way back after a while.** The network would stay paused and nobody would know. The way back tries until soju answers. If soju refuses, the move ends with that reason and the command that turns the network on.

## Consequences

The login for the direct connection is encrypted in the job and is wiped when the job moves, fails or starts its way back. It is never returned, and a new attempt needs it again. Channel keys that soju shares are used without being shown.

One network moves at a time. A network on its way back does not hold up the next one, and does not wait for it either.

While soju may be paused, the network cannot be edited, disconnected or removed. On its way back, only what soju can need to let blabbrr in again can change: the password and the trusted certificate, besides the name and the website. A change makes blabbrr try again at once. The network can also be removed then, which ends its waiting messages.

A message waits up to eight seconds in its request. After that the server answers 503 with the code `moving`, and the shared session asks again with the same tag without counting it as a failed attempt. Messages, joins, parts and nick changes of IRC clients wait up to 90 seconds, because those clients do not try again. Nothing is sent before the winning side is saved, so a message goes out once.

A failed job for old messages fails the move before anything changes. The person can try again or move without the old messages. In that case the fetched ones that were not added yet are dropped, so `import-soju` still works.

The last fetch compares by message ID, then by time and text, within ten minutes. It counts equal messages, so one that was written twice and saved once is added once. An answer to your own message that arrives late confirms the saved one instead of showing it again. The check goes through every chat while soju is still connected. The last fetch reads only chats whose newest message in soju is from ten minutes before the check or later, by soju's own clock, so a long list of old chats does not prolong the pause. Without the old messages, it never goes back further than the first message that blabbrr has. With the text logs of soju before 0.6.0, some messages can show twice, as in [ADR 0012](0012-reserve-message-ids-for-older-history.md).

soju before 0.10.0 forgets what it still owes each client when a network is updated over BouncerServ. A message that arrives between the resume and blabbrr's reconnect is then never repeated. The way back therefore fetches once more before it ends, and says so if it could not.

A network on soju never has an autobrr grant, so a move takes none away. The person can grant access afterwards.

The released request `/api/soju/move` still works for installed clients and refuses while a job runs for the network.
