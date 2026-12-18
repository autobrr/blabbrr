# blabbrr

Devices signed in to blabbrr share one account and its chat history.

## Language

**blabbrr account**

The single account on a blabbrr server. It owns the networks, conversations, history and settings shared by every device that signs in.

_Avoid_ IRC account, provider identity

**Sign-in identity**

A person's identity at the configured provider. Several sign-in identities can have access to the same blabbrr account.

_Avoid_ separate blabbrr user

**Sign-in session**

Access granted to one device through a supported sign-in method. It can expire or be revoked independently of other sessions.

**Built-in file hosting**

File sharing where the blabbrr server stores files and serves them through public links.

**Account upload destination**

An external service configured for the blabbrr account. Its settings and credentials are shared across the account’s devices.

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
