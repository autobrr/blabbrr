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

A message that you send from blabbrr normally comes back from the server with its time. When it does not come back within five seconds, or the connection drops first, blabbrr saves it with its own time and marks it. A marked message never stands in for an older one. If an older message has the same speaker and text and the two times are within a minute, both stay and the walk goes on, because the older one is probably the same message. When the answer comes after all, the message loses its mark and keeps the time it was saved with. Its place in the walk is the moment of the answer, because soju stored it then. A message that the server refused keeps its mark and is no copy of anything. Neither is one that came over a direct connection during a move that then failed, because soju never had it.

Only the answer to that message removes the mark: one with its label, one with its message ID, or its copy among the messages that soju sends or stored again after a reconnect. The same words from another client show as a message of their own.

This asks a few things of the fetch:

- blabbrr is connected before the first page is asked for. Before a page is stored, every live message that soju sent before its answer is saved.
- Pages are asked for with `CHATHISTORY BETWEEN` and an end far in the future. `AFTER` ends at the current time, so it hides messages after the clock has gone back.
- A conversation is fetched until a page brings nothing. The store refuses to compare before that, and refuses a page that does not follow the last stored one. In a busy conversation the fetch picks a whole second shortly after now as the end and ignores anything later, so an empty page always comes. It ignores those itself, because soju's text log reader stops at the first message past the end it is given.
- soju's text log reader gives up after 100 days without a file. An empty answer from further back than that means the fetch has to go on from 100 days later. A page that only moves the place does not finish the conversation. The reader also skips a message from exactly 00:00:00. Only a request backwards in time returns it. So where every time is a whole second, the fetch asks for each stretch in both directions and stores the backward answer when the two differ.
- The place of a page is the time of its newest message and a fingerprint of each message from that time, because several messages can share it.
- `CHATHISTORY TARGETS` returns at most 1,000 conversations, the oldest first. It counts detached channels and then leaves them out, so a page can be full and look short. A channel can also detach while the fetch is asking. So the fetch asks BouncerServ for every channel first, pages by time and stops at a page that had room for all channels. Channels that no page named are fetched by name. Only text logs, which have whole seconds, can list a channel under another name, that of its file. If soju does not name its channels, or has a thousand of them, the fetch stops after three pages without a new conversation and the job says that some messages could not be fetched.
- Text logs list a conversation by the time its file was written. When they are restored without their times, more than 1,000 conversations can share one second. soju then picks 1,000 of them, and no request returns the rest. The job adds the others and says that some messages could not be fetched.
- soju is asked without event playback. The store takes only messages, not joins and other activity.

Some messages show twice: those from around a step of soju's clock, those before a message that only one side has, such as one from somebody blocked in soju or from a channel after it was detached, and those from around a lost connection. Your own messages can also show twice if soju stamps them itself and its clock differs from the server's, or if blabbrr never got them back from the server.

Adding a network through soju and importing its messages both require soju 0.6.0 or newer. Earlier versions record whole seconds in text logs but send milliseconds in live chat. [soju 0.6.0](https://github.com/emersion/soju/commit/897c21dbb4f2bcad561d4fd08100f54f1c996428) made the two times agree. Upgrading after adding the network leaves the old timestamps in blabbrr, so an entire stretch of messages can still appear twice. Rounding those times could hide a genuine repeat.

soju lets ten messages through to the network at once and then one every two seconds, and signing in uses the same allowance. A message that waits longer than five seconds for that is saved with blabbrr's time and shows twice if its answer never comes. blabbrr saves your own message where its answer arrived among the others, so the two sides have the same order. If they still differ in text logs or on networks without message IDs, the messages before that place that arrived both ways show twice. That can happen when you send a message while old ones are still being added, on a network that does not send your own messages back. soju stamps yours then and the server stamps the others, so soju can keep them in another order than it sent them.

Three rare cases can lose a message. All of them need the same person to write the same text twice at the same time, which means the same second in text logs and the same millisecond otherwise:

- soju fails to store a live message, and the equal one is older.
- soju returns something that blabbrr does not keep, such as a CTCP request, and its clock then goes back to the time of an equal message from before that.
- The connection drops while old messages are fetched, and soju's clock goes back or differs from the server's. soju sends what was missed in order of time, so a message that belongs before the place of the fetch looks like an older one. Simulated chats that were built to be hard showed this twice in about 20 million.

After a lost connection, live chat can hold a message twice. If an equal message from the same moment came before live chat began, one of the two live copies stands in for it. The number of messages is right, but that one shows slightly later than it was written.

An earlier version gave each possible way to line up the two sides a score and took the best. Simulated chats showed that it lost messages in about 3% of the chats from text logs, and in 5 to 10% of all chats when the clock stepped. Better weights fixed some cases and broke others, because a score has to guess where the evidence runs out.

A resumed connection skips the reserved IDs, so it never replays older messages as new ones. They count as read, keep their mentions and send no alerts.

After copying older messages into a network offline, use the offline importer for any more history on that network. The app can only put messages below the first live line. Those copied offline go above the reserved IDs, so the offline importer releases an unused range as soon as it adds a message. A copy that adds nothing keeps it. A job that waited or had failed cannot go on after that, so it reads as unavailable and names the offline importer.

Keep a backup from before the upgrade. Once blabbrr has filled a reserved range, an earlier server can replay old messages as new events or ask clients to reload. Restoring the backup also discards messages received since it was taken.

Networks from before this change, and those that an offline importer creates, have no reserved IDs. They keep using the offline importers.

### The job

Each network that brings its older messages has one saved job: waiting, fetching, adding, and then done, failed or unavailable. The worker takes one network at a time. The pages, the place in each conversation and the state are in the user's database, so a restart continues with the next page and ends with the same result.

The fetch uses a second connection with its own client name. Asking for `draft/chathistory` on the live connection would make soju stop replaying what that connection missed. soju's replay has a gap of its own: it skips a conversation that another client already used and in which blabbrr has received nothing live yet. Catching up, described below, fetches what arrives there while blabbrr is disconnected. The job stores a page only once that is done.

soju asks for a receipt after every live message and repeats what has none after a reconnect. blabbrr answers once the message is saved, so a stop or a crash in between leaves it to be repeated. A receipt covers everything before it in that conversation, so a message that could not be saved holds back the later receipts of its conversation. blabbrr answers in arrival order. While a message waits for its place, a receipt for another chat can wait behind it for up to two seconds. soju repeats it after the next reconnect. soju repeats at most 4,000 messages, so blabbrr stops waiting once that many have followed. A stop asks soju for one last answer, saves everything before it, sends the receipts and takes nothing more, for at most two seconds. After a lost connection blabbrr still knows which saved messages have no receipt and skips them when soju repeats them. After a crash it does not, and a receipt can be sent without ever reaching soju. So blabbrr compares every repeat with what is saved before it goes in.

soju asks for no receipt for what it repeats and takes it for delivered as it sends it. The IRC library hands over a conversation's repeat once it is complete. A crash or a lost connection before that can lose the whole repeat, and catching up then fetches it. The job reads the network's own encrypted login each time it connects and keeps no copy.

A lost connection is tried again for five minutes. After that the job fails with a reason and keeps what it fetched, so Try again continues there. A soju that keeps messages in memory answers that it does not know the command, and that ends the job as unavailable. One conversation that soju cannot read fails the whole network, because the messages of a network are placed together. The reason names it.

When another client pauses or changes a network over BouncerServ, soju can store a last message and send it to nobody. Without a live copy of it, every earlier message from the text logs would show twice. So before the job stores a page, it looks for messages without a copy from the minute before the newest saved one. At the first one, it catches up once more in all conversations, and what was missed arrives as a new message. It does this once for each job, because messages from detached channels and blocked people never arrive live. A message that soju left out longer before that stays without a copy.

The job remembers which soju network it reads. When someone points the network at another one before the messages are added, the job drops what it fetched, with the empty conversations it made and nobody changed, and starts over, so the two never mix. The job checks this one last time in the step that starts the adding. A restart after that step goes on without soju. A soju that moves to another kind of message store between a failure and Try again looks the same, and messages from exactly 00:00:00 or behind a gap of 100 days can then stay behind.

soju sends at most 1,000 messages per request. When one timestamp fills a page, blabbrr asks from both ends. If it can’t tell whether the replies cover every message, it keeps what it received and reports a possible gap.

Adding rests four times as long as each step took, so live chat keeps most of the database.

Conversations that only soju knows start hidden. When the messages are in place, private chats with a message from the last 30 days open. Channels that were left or detached stay hidden, because soju is not in them or was asked to keep them out of sight, and search finds them. A hidden channel opens with its first live message or join, unless the person left it here. A private chat that the person closes during the job stays closed.

On networks that treat `nick[a]` and `nick{a}` as two people, blabbrr keeps both in one conversation. Their older messages then follow one another instead of mixing by time, and the ones that arrived both ways can show twice.

### Catching up after an absence

soju's replay alone can miss messages, so blabbrr also asks soju for everything since a saved mark. The mark says how far a network is certainly caught up. It is the time of a message from soju, not the time of the disconnect, and it only moves once everything before it is saved. A message that could not be saved stops it. If that message is from the same second as the mark, the mark goes back to before that second.

After each sign-in, a second connection lists the conversations with something since the mark and fetches those messages, from a minute earlier to be safe. Each one that has no saved copy becomes a new message: unread, with alerts, in soju's order. A conversation that blabbrr has never seen opens for it, and so does a closed private chat. Older history stays out. A network without a mark first looks where soju's messages end and starts there. It asks the conversations for their newest messages, the most recently listed ones first, and goes on past those without any, because a join alone also changes the time of a text log. An upgrade starts from the newest saved message. Older databases can show that messages were removed without saying which chat they came from. For that period, the extra history request skips a message if the chat has no older saved line to rule out deletion. The log gives only the count. Live messages and soju’s own replay still come through.

Live lines from soju wait until the missed ones before them are in place, for at most two seconds. When nothing was missed, that takes eight to ten round trips to soju, or less than half a second at 50 milliseconds each. It happens right after a sign-in, and in one conversation when blabbrr could not save a message there and fetches it again. Messages that you send leave at once and only wait for their place in the history.

- If a reconnect or a history request takes longer than two seconds, live chat continues. The missed messages arrive later, below newer ones. They are late, not lost.
- When something fails, blabbrr tries again from the same mark, one connection at a time. The wait starts at a quarter of a second, doubles up to 30 seconds and starts over after 30 seconds without an attempt. When the next try is more than half a second away, live chat is not held at all. So after several lost connections in a row, some messages are late.
- soju tells whether it has any history when blabbrr signs in. When it keeps messages in memory, there is no second connection and no wait, and the gap in its replay stays.

What live chat would not show stays out: people who are ignored here or blocked in soju, the invite commands and other commands that blabbrr sends when it signs in, and messages that were deleted here or removed by the history limit. On reconnect, blabbrr leaves detached channels hidden, as soju does. Importing history or moving off soju also fetches their messages without opening the channels. Commands are recognized without their text, by time and length. In the text logs of soju before 0.6.0, which cut the time that live chat got, the second has to match. Pointing the network at another soju network starts a new mark. Leaving soju removes it.

The history limit saves the time of the newest message that it removes from a conversation, in the same step and never past the mark. Your own messages stay, so the oldest one that is left says nothing about what was removed. While blabbrr is still catching up, the limit leaves messages after the mark alone for up to an hour. After that they go as usual, and come back once when soju hands them out again.

Only text logs can name `#a/b` as `#a-b`. blabbrr treats the two as one conversation only while everything soju hands over has whole seconds and no host names or message IDs. In text logs, deleting one of them also keeps out what the other missed before that moment. When you are in both, soju repeats a line under both names and the log does not say which one it was for. blabbrr then puts what it missed in the channel with the name of the file, so an alert for `#a/b` can arrive in `#a-b`.

Deleting a conversation saves up to which message it is gone, together with the deletion. For a private chat, that is the newest message blabbrr had. A later one opens the chat again. An earlier one that was still missing stays in soju, and so does one that already waited for its place. For a channel, it is the moment you left. Your own message that never came back from the server has only blabbrr's time, so blabbrr keeps its time, its length and a 16-bit check of its text until the catch-up has passed it. One whose answer came late is remembered the same way, by the time of the answer. The check only tells messages apart. It cannot give the text back, but someone who reads the database can test a guess against it. The same text from you within a minute stays out as well.

blabbrr also keeps when a conversation was deleted, for as long as the network stays on that soju. The job leaves out the older messages of that conversation, so getting old messages does not bring it back. If another channel shares its text log, that channel’s older messages stay in soju too, and the job reports a possible gap. A deletion from before this was saved cannot be told, so that conversation can come back. The time of the deletion comes from blabbrr’s clock. When that is ahead of soju’s, messages sent to a detached channel shortly after its deletion stay in soju during a move.

Some messages can still show twice or stay in soju:

- Text logs hold no host names. A missed message from someone who is ignored by host shows if that person is in no channel with you when blabbrr comes back.
- In text logs, soju lists a conversation by the time its file was written. When soju's clock is more than an hour behind the network's, a missed conversation can stay off the list until its next message.
- When the network's clock goes back by more than a minute, a message that blabbrr misses before the clock has passed the mark again stays in soju for good. It does not matter whether blabbrr was connected at the step. Following the clock back was tried twice. It cannot be told apart from a channel that replays its history when you join, so deleted chats and old history could show as new.
- With text logs, soju cannot tell `#a/b` and `#a-b` apart. Old messages from the two can be mixed, show twice or be deleted with the other channel. SQLite and PostgreSQL are not affected.
- If a connection drops within the first second after a network is added, a few messages from that second of the text log can show twice or out of order.
- soju names at most 1,000 conversations per request, and counts detached channels that it then leaves out. blabbrr compares each page with the number of channels that BouncerServ knows and asks on until a page had room for all of them. When 1,000 detached channels have something new before anything else does, soju names nothing, and a missed conversation can stay off the list. blabbrr writes one warning to its log.
- When more than 1,000 conversations have the same time, soju picks some of them and no request returns the others. That happens after its text logs are restored without their modification times, or when that many people write to you at the same time. blabbrr writes one warning to its log. Missed messages then stay in soju if they are in a conversation that soju already had and blabbrr has never shown.
- soju sends at most 1,000 messages per request. When one timestamp fills a page, blabbrr asks from both ends. If it can’t tell whether the replies cover every message, it keeps what it received and reports a possible gap. What only soju's own replay had can then come after a later message. The log of blabbrr names the conversation.

After these last three, blabbrr keeps checking for newer messages. It saves where each gap began, even across a restart. It clears a gap only after soju returns everything from that point.

A conversation tells the clients which change of its history only added older messages. A client that saw every change before it keeps what it shows and asks for more when the reader scrolls up. Older clients load the conversation again.

## Replies to imported messages

A reply can quote the original text. Preserve the channel rank when soju supplies it, so a reply to the operators stays with the operators. Text logs lose the rank. A public message and a message to the operators then look alike. A database can contain the same lines after a migration from text logs, and the IRC capabilities give no way to tell which storage soju uses.

When a text log repeats a message we already have, compare its text without the rank and keep the original. For channel chat from soju history, a bare nick, a whole-second timestamp and no rank or message ID leave the audience unknown. Save that fact with the message, even after a restart or a move to direct IRC. Private chats and live messages keep their normal reply behavior.

The server refuses both a reply plan and a send that names one of these messages as its reply target. That also protects someone using an older app. Web and Rune explain the restriction when the reader chooses Reply and keep the draft until the reader closes the reply bar. Sending a new message remains possible.
