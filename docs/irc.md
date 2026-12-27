# Connect to IRC

Choose **Add a network** in the sidebar. Choose **Another network** to enter any IRC server address, such as `irc.example.net:6697`, or pick a tracker from the list. blabbrr signs in, records history and rejoins your channels after a reconnect. No separate bouncer is required.

If you already use soju, choose **Import from soju** and find your networks. Import the checked networks to keep using soju, or [switch a network to direct IRC](#switch-from-soju-to-direct-irc) to share it with autobrr.

If the IRC network behind soju stops supporting message tags, blabbrr sends replies as plain text until support returns.

To bring over older messages, see [Import your history](migration.md). To share a direct connection with autobrr, [grant access to announcement channels](autobrr.md).

## Bring your old messages from soju

In **Import from soju**, **Bring old messages** is on by default for the checked networks. For a network already in blabbrr, the same list shows a **Get old messages** link. The import runs on the server, one network at a time. You can close the screen, chat and send messages while it runs, and it continues after a restart. Open **Import from soju** in **Add a network** to see progress while it runs or after a failure, and choose **Try again** to continue where it stopped.

Imported messages go above newer ones in each chat. They count as read, send no alerts, are never passed to autobrr, keep their mentions and can be searched. Private chats with a message from the last 30 days appear in the sidebar. Older private chats and channels you left or detached in soju stay out of the sidebar and can be found with **Search**.

- blabbrr can read both databases and text logs through soju. If soju keeps messages only in memory, the screen tells you there’s no history to bring over.
- soju’s text logs leave out who could read a channel message. A line meant for operators can look like one sent to everyone. You can read these lines, but blabbrr blocks **Reply** to avoid quoting them to the whole channel. Close the reply bar to send a new message. Private chats still work as usual.
- Keep the original modification times when you restore soju’s text logs, for example with `cp -a`. If more than 1,000 chats have the same timestamp, soju can leave some of them out of the list it sends to blabbrr.
- soju never stores NickServ messages, so they cannot be imported.
- On the first reconnect after an upgrade, blabbrr may find a gap where you deleted a chat or messages expired. If soju skips a message during replay and blabbrr can’t tell whether you deleted it, blabbrr leaves it in soju. The server log shows how many messages it left there. Check soju if you’re missing a conversation.
- A few messages from around the time of the import can appear twice, mostly with the text logs of soju before 0.6.0. Nothing is removed from soju.
- Networks added before blabbrr had this feature, or brought in with an offline importer, cannot pull old messages while blabbrr runs, and the list says so. For those, use [`blabbrr import-soju`](migration.md#copy-saved-history-from-soju) offline; it reads a SQLite backup only.

## Switch from soju to direct IRC

You can move one network at a time in the web client or Rune. A switch keeps the chats, bookmarks, read positions and storage rules already in blabbrr. Messages stored only in soju stay there. To include them, [bring your old messages from soju](#bring-your-old-messages-from-soju) while the network still uses soju.

1. [Back up blabbrr](storage.md#back-up-or-compress-history) and restart the server. In **Add a network**, choose **Import from soju**, sign in and select **Move to direct IRC** under the network. If several connections match, choose which one to replace.
2. Check the IRC server, port, TLS and nick. The IRC username can differ from the SASL account. Enter the upstream passwords you need. blabbrr doesn’t reuse your soju login.
3. Review the channels. Check for missing ones if soju couldn’t confirm the whole list. Detached, parted and hidden channels start unchecked. Enter any channel keys and invite commands. An invite is the bot’s nick followed by a space and the message. The bot receives it on every connection.
4. Pause that upstream in soju to free the nick. You can miss messages while it’s paused. Confirm the backup and pause, then choose **Connect and switch**. blabbrr tries the login and every selected channel before saving the connection.
5. Check the network and channels. If a check fails, the old connection stays saved. Correct the settings and retry, or resume the network in soju. After a successful switch, leave the old upstream paused to avoid a nick conflict.

blabbrr leaves your soju installation and other networks alone. A failed attempt can still send the invite commands you supplied to the IRC server.

## Trust a specific IRC certificate

Before choosing **Trust this certificate** on a failed connection or during **Move to direct IRC**, verify the SHA-256 fingerprint of the server's leaf certificate separately with the server admin. You can also enter space-separated fingerprints next to the TLS checkbox in **Add a network** or manage them in **Edit network**, using uppercase or lowercase hex with optional colons.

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

Clients that support IRCv3 chat history load older messages from blabbrr when they need them, including compressed history. Other clients get the last 50 messages of each channel and up to 200 unread messages of each private conversation when they connect, with a notice when more are waiting. Clients that support IRCv3 read markers share read positions with the web and desktop clients. Reading a conversation in one of them clears it everywhere and stops its pending notifications.
