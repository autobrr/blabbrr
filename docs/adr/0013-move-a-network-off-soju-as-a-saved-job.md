# Move a network off soju as a saved job

Only one of the two can hold the nick, so a move from soju to a direct connection has a gap. soju has to let go before blabbrr can connect. A stop, a lost answer or a refusal in that gap must not leave the network on both sides or on neither, and no message may be lost. The person asks once and does not have to stay.

So a move is one saved job for each network. Before each action outside blabbrr, the database already says what is about to happen. After a stop, the job reads that, asks soju what is true and continues.

| State | What happens | After a failure |
|---|---|---|
| waiting | Its old messages arrive first, if the person asked for them | failed |
| checking | Reads the channel modes in soju, tests the server, certificate and login, waits until everything that soju stored is saved here | failed |
| pausing | Messages wait from here. blabbrr saves everything that soju stored so far, then pauses the network | returning |
| fetching | Saves what soju sent up to the pause | returning |
| connecting | Connects directly and joins the channels, then saves what soju stored without sending it | returning |
| returning | Turns the network on again in soju, if blabbrr was the one to pause it | failed |

It ends as moved or failed. One transaction saves the direct settings and moved together, so the database always names one side. Signed in with the right nick counts as moved. Channels that refuse are listed with the reason and what they need, and never undo the move.

## Considered Options

- **Connect directly first and pause soju afterwards.** The nick is taken, so blabbrr would join under another one, and everyone in the channels would see both.
- **Keep both connections until the direct one is complete.** Networks limit connections, and every message in the overlap would arrive twice under two different IDs.
- **Give up on the way back after a while.** The network would stay paused and nobody would know. The way back tries until soju answers. If soju refuses, the move ends with that reason and the command that turns the network on.

## Consequences

The login for the direct connection is encrypted in the job and is wiped when the job moves, fails or starts its way back. It is never returned, and a new attempt needs it again. Channel keys that soju shares are used without being shown.

A channel that you join or leave in blabbrr while the move waits or checks counts for the move, too. Both are saved with the move, and the last one counts. The settings cannot tell: they do not name the channels that only soju joins, and they keep a channel that refused you. Opening a channel that you are already in changes nothing, so one that you left out stays out. A new channel goes through the same checks, so a key or an invite that is missing stops the move before the pause. After that, joins and parts wait like messages do.

One network moves at a time. A network on its way back does not hold up the next one, and does not wait for it either.

While soju may be paused, the network cannot be edited, disconnected or removed. On its way back, only what soju can need to let blabbrr in again can change: the password and the trusted certificate, besides the name and the website. A change makes blabbrr try again at once. The network can also be removed then, which ends its waiting messages.

A message waits up to eight seconds in its request. After that the server answers 503 with the code `moving`, and the shared session asks again with the same tag without counting it as a failed attempt. Messages, joins, parts and nick changes of IRC clients wait up to 90 seconds, because those clients do not try again. Nothing is sent before the winning side is saved, so a message goes out once.

A failed job for old messages fails the move before anything changes. The person can try again or move without the old messages. In that case the fetched ones that were not added yet are dropped, so `import-soju` still works. While a move runs, no client can start to add old messages to that network.

### No message stays behind

The check, the pause and the time after the pause each wait until every message that soju sent before that moment is saved here. Once the direct connection has the nick, one last look at soju brings what it stored and never sent. No step guesses from which time on something could be missing. blabbrr knows it in one of three ways:

- **The connection did not break.** soju stores a message and sends it in one step, in the same order for every client. So everything that it stored before it answers a ping has arrived before that answer. blabbrr then waits until those lines are saved, too.
- **The connection broke.** The catch-up of [ADR 0012](0012-reserve-message-ids-for-older-history.md) fetches what was missed. The move waits for it and runs no fetch of its own beside it.
- **The channel is detached.** soju never sends its messages here, so the move fetches them. It starts a minute before the last message from someone else that came through soju and is saved here. Without one, it starts at the beginning if the old messages were added, or else a minute before blabbrr first looked at soju. A detached channel that was not open here stays hidden. Its messages count as read and alert nobody.

The last look is needed because soju 0.8.2 and 0.11.1 close the connection to the IRC server shortly after they answer that a network is off. A message that arrives in between is stored and sent to nobody. The connection is certainly closed once the IRC server has given blabbrr the nick that soju used. Where one nick can have several connections, or the nick changes with the move, blabbrr relies on the time that signing in takes. blabbrr is in the channels by then, so this look costs no message. It compares what soju stored since a minute before the pause, and reads the detached channels, which are therefore no part of the pause either.

The direct connection already receives messages while the move can still turn back. blabbrr saves each of them before it reads the next one, so a refusal, a lost connection or a stop does not lose it. Until the last look ends, they wait in a table of their own, because what soju stored last is older. blabbrr then stores them in the order they came and removes each from that table in the same step. After a failed save, that message and the later ones wait for the next attempt. After a restart, the move looks once more and goes on from there. If the move turns back first, it takes that look before soju turns the network on again. soju has no copy of these messages. They carry a mark, so that no comparison with soju counts them and the place where a detached channel goes on stays the same. Joins, topics and member lists from the direct connection wait until the network has moved, so they can stand below the first messages.

A move that fails makes the same comparison on the way back. The place from which it compares stays where it was at the pause, however long the network was off. What it finds then can stand below newer messages. When soju cannot answer for 30 seconds, the messages from the direct connection show without waiting any longer.

The wait shows how many messages it has read, and it ends:

- A soju that stores no history has nothing to fetch, so the move goes on. A message from the moment between its answer and the closed connection is then lost.
- When soju cannot be reached, cannot read its messages or does not say which channels are detached, the step ends with that reason after five minutes without progress, or three once the messages wait. A login that soju refuses ends it at once. So does a gap that soju cannot fill: a timestamp that fills a page, so blabbrr can’t tell whether it has every message, or more conversations than soju can list. The gap is saved, so another attempt or a restart does not move without those messages. It is gone once soju returns everything from that point, or once the conversation is deleted here.
- When the connection breaks more than five times before everything is here, the step ends and says that the connection keeps breaking.

Before the pause this changes nothing in soju. After it, the network goes back. If the wait fails on the way back, the reason says that messages can be missing here and are still in soju.

This cannot find a message that never arrived live and that soju stamped more than a minute earlier than the newest one here. That takes a clock that goes back, as [ADR 0012](0012-reserve-message-ids-for-older-history.md) describes. In a detached channel, only the messages of that channel count, or the moment blabbrr began if it has none of them. So a move after such a step can leave a missed message in soju. A move never deletes soju's history, so it can still be read there.

soju can also store a message without sending it when another client changes the network over BouncerServ while blabbrr is connected. blabbrr does not notice that at once. The last look and [the job for old messages](0012-reserve-message-ids-for-older-history.md#the-job) find such a message only if it is from the last minute before the newest one here. The last look also finds it in a detached channel.

When a channel is detached right after blabbrr came back and before the catch-up has read it, blabbrr can have a newer message from it than the ones it missed. The ones from more than a minute before that message then stay in soju, too.

Messages from people who are blocked in soju also stay there, as in live chat. So do the messages of a detached channel from before it was deleted here. If another detached channel shares its text log, that channel’s messages from before that moment stay there too, and a job for old messages reports a possible gap. Which messages can show twice is listed in ADR 0012.

A random test makes moves with new and known chats, detached channels, broken connections, restarts, clock steps in both directions, both kinds of storage, and people who talk before, during and after the pause. It compares every message, also those that arrived directly before a move ended, and counts those of these limits apart. `BLABBRR__RANDOM_MOVES` sets how many moves it makes.

soju before 0.10.0 forgets what it still owes each client when a network is updated over BouncerServ. The catch-up reads what soju stored and does not depend on that.

A network on soju never has an autobrr grant, so a move takes none away. The person can grant access afterwards.

The released request `/api/soju/move` still works for installed clients and refuses while a job runs for the network.

### Preview networks before queuing a move

Adding or moving a network requires soju 0.6.0 or newer. Even when the user leaves old messages behind, a move can read recent history to cover the switch. The [same timestamp rule](0012-reserve-message-ids-for-older-history.md) applies to those messages.

soju does not send its version at sign-in. In releases before 0.6.0 it sends `CHATHISTORY` without `MSGREFTYPES` in the server settings. From 0.6.0 it advertises both on a network with saved history, including `timestamp` in `MSGREFTYPES`. It sends neither when listing networks or keeping messages only in memory. blabbrr checks this combination on soju connections so that a server without saved history can still move networks. Existing connections and ordinary reconnects keep working.

Listing networks must not connect blabbrr to their IRC servers or join their channels. `/api/soju/preview` reads the list from soju without adding networks. It looks up details for up to four networks at once. The lookups share a 20-second deadline. If a lookup fails or runs out of time, the network stays on the list with the available details and an incomplete channel list.

For a move, `/api/soju/setup` checks the selection against a fresh list from soju. It saves the new networks and queues the moves in one transaction. If any choice is invalid, it saves none of them. Once queued, each move can finish or fail independently.

On older versions, the preview asks the user to upgrade before it looks up individual networks. For each lookup it sends `AWAY :*` before registration to preserve the user’s away status. soju 0.6.x ignores this command until registration, so the user can briefly appear online during the lookup.

**Try again** uses the last attempt’s nonsecret settings until the client restarts. The user enters passwords, keys and invite commands again.

If soju refuses to turn the network back on, the server sets `refusedResume`. Clients can distinguish that failure from a network the user had already paused.
