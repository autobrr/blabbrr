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

A message that arrived both ways is kept once. blabbrr lines up the end of the older messages with the start of the live ones by speaker, text and time, or by message ID where both have one. soju's text logs keep whole seconds and no message IDs, so identical messages in one second are told apart by their order. For this to work, every live message up to the end of the fetch has to be saved before the two are compared. The fetch of a conversation also has to end at least a second after its first live message. Otherwise identical messages in that second cannot be told apart. The fetch reports the time, by soju's clock, up to which it is complete, because the last message of a quiet conversation does not show that. It also reports the newest message that was saved once the fetch was complete. Messages saved after that are not compared, so a clock that steps back later cannot hide older ones. When nothing lines up, blabbrr keeps every older message, because a message that shows twice does less harm than one that is lost.

A resumed connection skips the reserved IDs, so it never replays older messages as new ones. They count as read, keep their mentions and send no alerts.

Networks from before this change, and those that an offline importer creates, have no reserved IDs. They keep using the offline importers.
