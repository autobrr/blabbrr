# Connect to IRC

Choose **Add a network** in the sidebar. Choose **Another network** to enter any IRC server address, such as `irc.example.net:6697`, or pick a tracker from the list. blabbrr signs in, records history and rejoins your channels after a reconnect. No separate bouncer is required.

**Import from soju** requires **soju 0.6.0 or newer**. You can connect through soju or [move your networks to blabbrr](#switch-from-soju-to-direct-irc). You can share a network with autobrr once blabbrr connects to IRC directly.

If the IRC network behind soju stops supporting message tags, blabbrr sends replies as plain text until support returns.

To bring over older messages, see [Import your history](migration.md). To share a direct connection with autobrr, [grant access to announcement channels](autobrr.md).

## Bring your old messages from soju

Upgrade to **soju 0.6.0 or newer** before adding a network, even if you plan to import its history later. Earlier versions record different times in live chat and text logs. If you add the network first and upgrade later, a history import can show the same messages twice.

Existing connections keep working on older versions. You can keep your database and text logs when you upgrade.

Open **Add a network**, choose **Import from soju**, enter your login details and choose **Find networks**. If you left this screen open during the upgrade, choose **Find networks** again.

When soju has saved history, **Bring old messages** is on by default. For a network already connected through soju, choose **Keep using soju** and look for **Get old messages** beside the network.

You can close the screen and keep chatting. The server imports one network at a time and resumes after a restart. To check progress, open **Add a network** and choose **Import from soju**. If an import stops with an error, choose **Try again**. If the move also failed, choose **Get old messages** to resume the import or **Retry move** to try the move again.

Imported messages go above newer ones in each chat. They count as read, send no alerts, are never passed to autobrr, keep their mentions and can be searched. Private chats with a message from the last 30 days appear in the sidebar. Older private chats and channels you left or detached in soju stay out of the sidebar and can be found with **Search**.

- blabbrr can read both databases and text logs through soju. If soju keeps messages only in memory, the screen tells you there’s no history to bring over.
- soju’s text logs leave out who could read a channel message. A line meant for operators can look like one sent to everyone. You can read these lines, but blabbrr blocks **Reply** to avoid quoting them to the whole channel. Close the reply bar to send a new message. Private chats still work as usual.
- Keep the original modification times when you restore soju’s text logs, for example with `cp -a`. If more than 1,000 chats have the same timestamp, soju can leave some of them out of the list it sends to blabbrr.
- soju never stores NickServ messages, so they cannot be imported.
- On the first reconnect after an upgrade, blabbrr may find a gap where you deleted a chat or messages expired. If soju skips a message during replay and blabbrr can’t tell whether you deleted it, blabbrr leaves it in soju. The server log shows how many messages it left there. Check soju if you’re missing a conversation.
- A message that arrives during the import can still appear twice if the network doesn’t confirm delivery. The original messages stay in soju.
- Networks added before blabbrr had this feature, or brought in with an offline importer, cannot pull old messages while blabbrr runs, and the list says so. For those, use [`blabbrr import-soju`](migration.md#copy-saved-history-from-soju) offline; it reads a SQLite backup only.

## Switch from soju to direct IRC

Moving a network requires **soju 0.6.0 or newer**, even with **Bring old messages** off. blabbrr checks for messages that arrive while the connection switches.

Open **Add a network**, choose **Import from soju** and sign in to soju. Select the networks you want.

- Choose **Keep using soju** to connect through soju. You can return to this screen to move them later.
- Choose **Move to blabbrr** to connect directly to IRC. Check **Connection details** and **Channels and invites** for each selected network. Enter any passwords, channel keys or invite commands it needs.

blabbrr checks the connection before pausing each network in soju. Other devices using soju will see that network offline. Your account and history stay in soju.

The networks move one at a time. While a connection switches, messages you send to that network wait. You can close the progress screen and keep chatting on other networks.

If one move fails, the others continue. Open **Import from soju** to see what happened. Check whether the network is back online in soju. If soju refused to reconnect it, follow the instructions shown for that network. Choose **Try again** to retry the move. If the history import also failed, choose **Retry move**. Enter the passwords, keys and invite commands again.

- A network already in blabbrr keeps its chats, bookmarks, read positions and storage rules.
- Use the IRC network’s own credentials. blabbrr never uses your soju password to sign in to IRC.
- Check for missing channels if soju couldn’t confirm the whole list. Channels you detached, hid or left start unchecked.
- For an invite command, enter the bot’s nick, a space and the message. blabbrr sends it on each connection, including a move attempt that might fail.
- If a channel refuses the join, the network can still move. Check the progress screen for the channel name and reason.
- After a move, leave the network paused in soju. Turning it on there brings back a second connection with your nick.

## Trust a specific IRC certificate

Before choosing **Trust this certificate** on a failed connection or during a move from soju, verify the SHA-256 fingerprint of the server's leaf certificate separately with the server admin. You can also enter space-separated fingerprints next to the TLS checkbox in **Add a network** or manage them in **Edit network**, using uppercase or lowercase hex with optional colons.

With fingerprints saved for a network, blabbrr accepts only the listed certificates and rejects all others, ignoring issuer, expiration and hostname. Remove the last fingerprint to restore normal TLS verification.

## Use your own IRC client

IRC clients such as irssi, WeeChat, HexChat or Halloy can share your chat with the web and desktop clients. Start blabbrr with a TLS listener for them. It is off by default and separate from the autobrr listener.

```sh
./blabbrr serve --irc-listen 0.0.0.0:6697 \
  --irc-cert /path/to/cert.pem --irc-key /path/to/key.pem
```

When the certificate files are renewed, new connections use them without a restart.

In the client, connect to that address with TLS and sign in with SASL PLAIN, or with a server password where SASL is missing. Use your blabbrr username and either your password or an IRC token from `./blabbrr irc-token create --name DEVICE`. An IRC token keeps working after a password change and can be revoked on its own.

Each connection follows one network. With one network, sign in as `USERNAME`. With more than one, sign in as `USERNAME/NETWORK`, such as `silt/Libera`. With SASL put that in the SASL username. With a server password put it in the client's username setting. Clients that support soju's bouncer networks, such as Goguma and senpai, can sign in as `USERNAME` and list your networks and open each one themselves. They see networks you add, rename or remove in blabbrr. Add and edit networks in blabbrr itself.

The client sees your channels, topics and members when it connects. Messages it sends go to the network, into your history and to every other client. Raw commands such as `WHOIS` or `LIST` answer only the client that sent them. `QUIT` disconnects only that client, and blabbrr stays on the network. While no client is attached to a network, auto away can mark you away there.

A client can ask for `away-notify`, `account-notify`, `chghost` and `extended-join`. It then hears when someone in its channels goes away or comes back, signs in or out, or gets a new host, and each join names the person's account and real name. blabbrr passes on what the network sends. A network without these capabilities sends no changes, and its joins show no account and the nick as the real name. `WHO` and `WHOIS` still tell you who was away before the client connected.

Typing notices, reactions and replies need message tags on the IRC network. On a network without them, blabbrr tells the client not to offer them and drops any typing notices and reactions it still sends.

Clients that support IRCv3 chat history load older messages from blabbrr when they need them, including compressed history. Other clients get the last 50 messages of each channel and up to 200 unread messages of each private conversation when they connect, with a notice when more are waiting. Clients that support IRCv3 read markers share read positions with the web and desktop clients. Reading a conversation in one of them clears it everywhere and stops its pending notifications.
