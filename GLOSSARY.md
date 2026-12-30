# blabbrr

Each blabbrr user has their own chat on a shared server. Their devices share it, and no other user can see it.

## Language

### Users and sign-in

**blabbrr user**

A person's own place on a blabbrr server. It owns the networks, conversations, history, settings, uploads and alerts that no other user can see or change.

_Avoid_ blabbrr account, IRC account, provider identity

**Admin**

A blabbrr user who may manage the server and its other users. The first user is always an admin.

**Tenant**

Everything one blabbrr user owns on the server, kept apart from every other user's.

_Avoid_ workspace

**Control plane**

The server's record of its blabbrr users, their sign-in sessions, their linked sign-in identities and their IRC tokens. It holds no chat.

**Sign-in identity**

A person's identity at the configured provider. It is linked to exactly one blabbrr user.

_Avoid_ blabbrr user

**Sign-in session**

Access granted to one device of one blabbrr user through a supported sign-in method. It can expire or be revoked independently of other sessions, and alerts to that device end with it.

**Lasting sign-in**

A sign-in session of a **Native client** without the 30-day end. It ends when the device signs out, the password changes, or the user or the sign-in method is no longer allowed. A browser never gets one.

_Avoid_ permanent session, remembered login

**IRC token**

A password that one external IRC client uses to reach a blabbrr user's chat. It can be revoked on its own without changing the user's password.

_Avoid_ app password

**External IRC client**

An IRC program, such as irssi or WeeChat, that signs in to blabbrr's IRC listener with an IRC token or the user's password and follows one of that user's networks alongside the web and desktop clients.

_Avoid_ downstream (except in code that also speaks to the network upstream)

**Secure chat connection**

A connection from a client to the blabbrr server over HTTPS, or over HTTP to a loopback address. Clients send the account password, the IRC operator password and upload destination keys only over a secure chat connection.

_Avoid_ secure server, TLS mode

### Clients and versions

**Native client**

A blabbrr app installed on a device that updates separately from the server: Rune or a phone client. The web client is not one, because the server serves it. Not an **External IRC client**.

**Minimum server version**

The oldest server version a native client build works with. A native client signed in to an older server asks the person to have the server updated.

_Avoid_ API version, compatibility level

**Minimum client version**

The oldest native client version a server still works with. An older native client asks the person to update it.

_Avoid_ API version, compatibility level

**Server feature**

A named ability that a server gained after the first stable release. A native client hides what depends on a feature its server does not list.

_Avoid_ capability, which is an IRC term here

### Files and uploads

**Built-in file hosting**

File sharing where the blabbrr server stores files and serves them through public links.

**Account upload destination**

An external service configured by a blabbrr user. Its settings and credentials are shared across that user’s devices.

**Dedicated file hostname**

A hostname reserved for publicly serving files stored by blabbrr, separate from the hostname used to access chat.

**Upload destination**

The service selected to receive a file and supply the link for the message draft.

**Default upload destination**

The destination used for pasted and dropped files unless the person explicitly chooses another destination.

**Destination approval**

A device’s confirmation that a specific destination may receive files.

**Upload service**

An external file host, distinct from the sign-in provider.

**External upload**

A transfer from a device directly to another service that hosts the file and provides a shareable link.

**Upload grant**

Authorization for one prepared transfer to a specific destination version. An upload service may require a reusable token.

### Chat

**Reserved message IDs**

The message IDs that blabbrr sets aside below the first live message of a network when the network is added, so that older messages can go in later without changing the ID of a saved one.

**Backfill**

Bringing the messages that a bouncer saved before blabbrr was added into the same conversations, below the live ones. The messages are fetched first, compared with the saved ones and then placed on the network's reserved message IDs.

_Avoid_ import (the offline import of a database copy), playback

**Move off soju**

Changing one network from soju to a direct connection as a saved job that pauses the network in soju. It ends as moved, or as failed with the network back on soju and a reason.

_Avoid_ migration, switch (the released one-step request)

**Offer**

A network listed by soju before you choose what to import or move. An offer includes the details soju can provide and any matching connection in blabbrr. Viewing an offer saves nothing.

**Link preview**

A card under a message that shows a linked page's title, description or picture. The blabbrr server fetches it when Link previews is on.

**GIF**

A moving picture in a link preview, whether the file is an animated GIF, an animated WebP or an APNG. Settings and controls call all three GIFs.

_Avoid_ animation, video

**Emoji shortcode**

A colon-delimited name for a Unicode emoji, such as `:grimacing:` for 😬.

**Emoticon**

A text expression such as `:D` that blabbrr can convert to an emoji. Turning off emoticon conversion leaves shortcode completion available.

**On connect**

An ordered list of commands that blabbrr runs on each new IRC connection for one network after account sign-in. It can include a separate IRC operator sign-in.

**Invite command**

A private message to a bot, written as the bot’s nick followed by the message.

**Network notice**

A notice shown in the network window, whether a person, a service or the server sent it. Personal invitations are a separate kind of message in that window.

**Personal invitation**

An invitation addressed to you that blabbrr did not request automatically.

**Excluded private chat**

A private conversation you have left out of Mentions. Its messages remain searchable and count as ordinary unread activity.

**Push relay**

The service the project runs to forward encrypted alerts from a self-hosted blabbrr server to Apple's and Google's push services. It cannot read an alert.

_Avoid_ push server, gateway, proxy

**Push address**

The address a device gives its blabbrr server to receive alerts. A browser's push address comes from the browser's push service. A phone app's comes from the push relay.

_Avoid_ endpoint, subscription

**Active client**

A client whose device had input in the last two minutes and is not locked. While a sign-in session has one, alerts to the user's other devices wait. An **External IRC client** never counts, and auto away follows attached clients instead.

_Avoid_ online, present, focused

**Relay limit**

The number of alerts the push relay accepts for one blabbrr account across all its phones per UTC day and per minute. The relay tracks this by VAPID public key.

**Pinned**

A single ordered list of the channels and private chats you pin across your networks. Each conversation keeps its own network. Its place in Pinned is separate from its place among unpinned conversations.
