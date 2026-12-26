# Connect to IRC

Choose **Add a network** in the sidebar. Choose **Another network** to enter any IRC server address, such as `irc.example.net:6697`, or pick a tracker from the list. blabbrr signs in, records history and rejoins your channels after a reconnect. No separate bouncer is required.

If you already use soju, choose **Import from soju** to bring in its networks. Keep using soju, or [move the networks to blabbrr](#switch-from-soju-to-direct-irc) to connect to IRC directly and share them with autobrr.

If the IRC network behind soju stops supporting message tags, blabbrr sends replies as plain text until support returns.

To bring over older messages, see [Import your history](migration.md). To share a direct connection with autobrr, [grant access to announcement channels](autobrr.md).

## Bring your old messages from soju

In **Import from soju**, **Bring old messages** is on by default for the selected networks. For a network already in blabbrr, the same list shows a **Get old messages** link. The import runs on the server, one network at a time. You can close the screen, chat and send messages while it runs, and it continues after a restart. Open **Import from soju** in **Add a network** to see progress while it runs or after a failure, and choose **Try again** to continue where it stopped.

Imported messages go above newer ones in each chat. They count as read, send no alerts, are never passed to autobrr, keep their mentions and can be searched. Private chats with a message from the last 30 days appear in the sidebar. Older private chats and channels you left or detached in soju stay out of the sidebar and can be found with **Search**.

- blabbrr reads from soju over IRC, so it does not matter whether soju saves messages in a database or in text logs. A soju that keeps messages in memory only has none to give, and the screen says so.
- soju never stores NickServ messages, so they cannot be imported.
- A few messages from around the time of the import can appear twice, mostly with the text logs of soju before 0.6.0. Nothing is removed from soju.
- Networks added before blabbrr had this feature, or brought in with an offline importer, cannot pull old messages while blabbrr runs, and the list says so. For those, use [`blabbrr import-soju`](migration.md#copy-saved-history-from-soju) offline; it reads a SQLite backup only.

## Switch from soju to direct IRC

Open **Add a network** and choose **Import from soju**. Sign in with your soju account, then select the networks you want.

- Choose **Keep using soju** to connect through soju. You can return to this screen to move them later.
- Choose **Move to blabbrr** to connect to IRC directly. Enter each network’s IRC password if it needs one. Check the channels that need a key or an invitation.

blabbrr moves one network at a time and pauses it in soju, so other devices using soju will see it offline. Your soju account and messages stay there. You can close this screen and keep chatting while old messages arrive. Messages you send to a network while it moves wait and go out once.

If a network needs attention, open **Import from soju** again, read the reason and choose **Try again**. Until it has moved, it stays on soju, or goes back to it. Enter its passwords, channel keys and invite commands again. blabbrr keeps them only while the network moves.

- A network already in blabbrr keeps its chats, bookmarks, read positions and storage rules.
- blabbrr checks the server, the certificate and the login before it pauses anything. It never uses your soju password for an IRC network.
- Under **Channels and invites**, check for missing channels if soju couldn’t confirm the whole list. Channels that you detached, left or hid start unchecked. An invite command is the bot’s nick followed by a space and the message. blabbrr sends it each time it connects.
- A channel that refuses you does not stop the move. The screen names it and what it needs.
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

In the client, connect to that address with TLS and sign in with SASL PLAIN, or with a server password where SASL is missing. Use your blabbrr username and either your password or an IRC token from `./blabbrr irc-token create --name DEVICE`. An IRC token keeps working after a password change and can be revoked on its own.

Each connection follows one network. With one network, sign in as `USERNAME`. With more than one, sign in as `USERNAME/NETWORK`, such as `silt/Libera`. With SASL put that in the SASL username. With a server password put it in the client's username setting. Clients that support soju's bouncer networks, such as Goguma and senpai, can sign in as `USERNAME` and list your networks and open each one themselves. They see networks you add, rename or remove in blabbrr. Add and edit networks in blabbrr itself.

The client sees your channels, topics and members when it connects. Messages it sends go to the network, into your history and to every other client. Raw commands such as `WHOIS` or `LIST` answer only the client that sent them. `QUIT` disconnects only that client, and blabbrr stays on the network. While no client is attached to a network, auto away can mark you away there.

A client can ask for `away-notify`, `account-notify`, `chghost` and `extended-join`. It then hears when someone in its channels goes away or comes back, signs in or out, or gets a new host, and each join names the person's account and real name. blabbrr passes on what the network sends. A network without these capabilities sends no changes, and its joins show no account and the nick as the real name. `WHO` and `WHOIS` still tell you who was away before the client connected.

Clients that support IRCv3 chat history load older messages from blabbrr when they need them, including compressed history. Other clients get the last 50 messages of each channel and up to 200 unread messages of each private conversation when they connect, with a notice when more are waiting. Clients that support IRCv3 read markers share read positions with the web and desktop clients. Reading a conversation in one of them clears it everywhere and stops its pending notifications.
