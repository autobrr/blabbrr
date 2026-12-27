# Reserve message IDs for older history

A message ID is also a position. The clients page through a conversation by ID, resume a live connection after the last ID they saw and keep read positions as IDs. Mentions and search sort by it. When someone adds a network that soju already kept for them, blabbrr starts saving live messages at once, and older ones can no longer get lower IDs. The offline importers solve this by renumbering a copy of the database while blabbrr is stopped. That is too much to ask of a running server.

So every network that is added in the app gets 2^28 message IDs, about 268 million, set aside below its first live message. Older messages go in from the top of that range downwards, newest first, across all conversations of the network. A live message never waits for them and never changes its ID.

IDs have to stay below 2^53, because the web client and the shared session read them as JavaScript numbers. blabbrr stops reserving at half of that, which is after about 16 million added networks. A network added after that works but takes no older messages.

## Considered Options

- **Renumber the live messages when the older ones arrive.** Every client would have to throw away what it loaded, and live chat would wait while the database is rewritten.
- **Sort by time instead of by ID.** Released clients page, resume and mark messages read by ID, and they stay supported for 12 months.
- **Reserve a range for each conversation.** Mentions and search across a network would then list one conversation after the other instead of following time.
- **Use negative IDs.** Released clients treat 0 as the start of history, so they would never ask for anything below it.

## Consequences

Older messages wait in the database until all conversations of the network have been fetched. Only then is the newest one known, and only then can they go in by time. Each step moves up to 128 messages with their search entries and the progress in one transaction, so a crash continues where it stopped.

A message that arrived both ways is kept once, but only when blabbrr is sure. An older message is left out if live chat holds its copy, and in every doubtful case both stay, because a message that shows twice does less harm than one that is lost.

blabbrr walks backwards from the newest older message. The same message ID, speaker and text always make a copy. Without IDs, a copy has the same speaker, text and time. soju's text logs have whole seconds and no message IDs, so there the copies also have to come in the same order. At the first message without a copy, the walk stops trusting times, and from there on only a message ID counts. It also stops where soju's clock went back, and a live message from after such a step proves nothing.

A live message without a shared ID only counts if it was saved before that page of older messages was. soju stores a message before it sends it, so such a copy must turn up in that page or a later one.

This asks a few things of the fetch:

- blabbrr is connected before the first page is asked for. Before a page is stored, every live message that soju sent before its answer is saved.
- Pages are asked for with `CHATHISTORY BETWEEN` and an end far in the future. `AFTER` ends at the current time, so it hides messages after the clock has gone back.
- A conversation is fetched until a page brings nothing. The store refuses to compare before that, and refuses a page that does not follow the last stored one. In a busy conversation the fetch picks a whole second shortly after now as the end and ignores anything later, so an empty page always comes. It ignores those itself, because soju's text log reader stops at the first message past the end it is given.
- soju's text log reader gives up after 100 days without a file. An empty answer from further back than that means the fetch has to go on from 100 days later. A page that only moves the place does not finish the conversation. The reader also skips a message from exactly 00:00:00. Only a request backwards in time returns it.
- soju is asked without event playback. The store takes only messages, not joins and other activity.

Some messages show twice: those from around a step of soju's clock, those before a message that only one side has, such as one from somebody blocked in soju, and those from around a lost connection. Your own messages can also show twice if soju stamps them itself and its clock differs from the server's.

Three rare cases can lose a message. All of them need the same person to write the same text twice at the same time, which means the same second in text logs and the same millisecond otherwise:

- soju fails to store a live message, and the equal one is older.
- soju returns something that blabbrr does not keep, such as a CTCP request, and its clock then goes back to the time of an equal message from before that.
- The connection drops while old messages are fetched, and soju's clock goes back or differs from the server's. soju sends what was missed in order of time, so a message that belongs before the place of the fetch looks like an older one. Simulated chats that were built to be hard showed this twice in about 20 million.

After a lost connection, live chat can hold a message twice. If an equal message from the same moment came before live chat began, one of the two live copies stands in for it. The number of messages is right, but that one shows slightly later than it was written.

An earlier version gave each possible way to line up the two sides a score and took the best. Simulated chats showed that it lost messages in about 3% of the chats from text logs, and in 5 to 10% of all chats when the clock stepped. Better weights fixed some cases and broke others, because a score has to guess where the evidence runs out.

A resumed connection skips the reserved IDs, so it never replays older messages as new ones. They count as read, keep their mentions and send no alerts.

After copying older messages into a network offline, use the offline importer for any more history on that network. The app can only put messages below the first live line. Those copied offline go above the reserved IDs, so the offline importer releases an unused range as soon as it adds a message. A copy that adds nothing keeps it.

Keep a backup from before the upgrade. Once blabbrr has filled a reserved range, an earlier server can replay old messages as new events or ask clients to reload. Restoring the backup also discards messages received since it was taken.

Networks from before this change, and those that an offline importer creates, have no reserved IDs. They keep using the offline importers.
