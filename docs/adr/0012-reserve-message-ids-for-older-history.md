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

What counts as a copy depends on how exact soju's times are. If its times have milliseconds, a copy has the same message ID, or the same speaker, text and time. soju's text logs have whole seconds and no message IDs, so there blabbrr walks backwards from the newest older message. It leaves messages out as long as each has a copy in live chat with the same speaker, text and second, in the same order. It stops at the first message without a copy, and where soju's clock went back. Either way, a live message only counts if it was saved before that page of older messages was. soju stores a message before it sends it, so such a copy must turn up in that page or a later one.

This asks three things of the fetch:

- blabbrr is connected before the first page is asked for. Before a page is stored, every live message that soju sent before its answer is saved.
- A conversation is fetched until a page brings nothing. The store refuses to compare before that, and refuses a page that does not follow the last stored one. In a busy conversation the fetch picks an end time shortly after now and ignores anything later, so an empty page always comes.
- soju is asked without an end time. Its text log reader stops at the first message past the end and would hide those after it when the clock has gone back.

Some messages show twice: those from around a step of soju's clock, those after a message that only one side has, such as one from somebody blocked in soju, and those from around a lost connection. One case can lose a message. If soju fails to write a live message to its text log, and the same person wrote the same text in the same second, one of the two can go missing.

An earlier version gave each possible way to line up the two sides a score and took the best. Simulated chats showed that it lost messages in about 3% of the chats from text logs, and in 5 to 10% of all chats when the clock stepped. Better weights fixed some cases and broke others, because a score has to guess where the evidence runs out.

A resumed connection skips the reserved IDs, so it never replays older messages as new ones. They count as read, keep their mentions and send no alerts.

Networks from before this change, and those that an offline importer creates, have no reserved IDs. They keep using the offline importers.
