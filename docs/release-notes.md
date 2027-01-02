# Release notes

## Unreleased

### Unignore someone from their menu

If you ignore someone, their nickname’s menu now shows **Unignore** instead of **Ignore**. This needs an updated server and an updated app. If you ignored a mask such as `*!*@host.example`, type `/unignore` followed by that mask.

### Move from soju on one screen

**Import from soju** now requires **soju 0.6.0 or newer** to add networks, bring in old messages or switch to direct IRC. Existing connections keep working on older versions.

Choose your networks and decide whether to keep using soju or connect directly to IRC. You can bring old messages with you either way and keep chatting while they load.

During a [move to blabbrr](irc.md#switch-from-soju-to-direct-irc), soju pauses one network at a time. Other devices using soju will see that network offline. Your soju account and messages stay there. If one network needs attention, you can retry it while the others continue.

On older blabbrr servers, Rune still moves one network at a time.

You can read channel messages from soju’s text logs. When the log leaves out who could read a message, blabbrr blocks **Reply** so you don’t accidentally quote it to the whole channel. You can still send a new message.

### Move from Quassel in one step

`blabbrr import-quassel` now brings your networks, logins and channels along with the messages. It copies large histories in parallel. See [Move from Quassel](migration.md#move-from-quassel).

**The command that copies only history is now `blabbrr import-quassel history`.** Its options are the same. Without `history`, the command writes to your data folder right away and has no preview.

### Stay signed in on Rune and the phone clients

Signing in to Rune or a phone client with **Stay signed in on this device** on (the default) now lasts until that device signs out or your password changes. Before, every sign-in ended 30 days after it started, even while in use, and on a phone that also stopped alerts without warning. Alerts now keep coming for as long as the device stays signed in. Creating the first account in Rune also gives a sign-in that lasts.

A sign-in in a browser still ends after 30 days. So does a sign-in in Rune or a phone client with that option off, and the app forgets it when it closes. The change takes effect at the next sign-in with an updated server and an updated app. A device already signed in keeps its 30 days and then asks once more.

**A lost phone or computer stays signed in until your password changes.** On another device, open **Settings → Account → Change password**. That signs out every other device and stops your autobrr grants, which you must [issue again](autobrr.md).

If you cannot change it there because you forgot your password or sign in through OpenID Connect, the person who runs the server can run `./blabbrr reset-password --username NAME` to sign out all your devices. Because blabbrr asks an OpenID Connect provider only at sign-in, removing or blocking a person at the provider does not sign out a Rune or phone client that is already signed in.

### Sign-ins take turns on a busy server

blabbrr now checks two sign-in passwords at a time and lets the others wait up to 5 seconds. Before, many attempts at once could use up the server's memory. If you see "server busy, try again in a few seconds", blabbrr has not checked your password yet, so sign in again.

### Everyday chat in the demo

`blabbrr demo` now fills its simulated network with chat about tech, hobbies and open source. Each chat message appears once in the history of a new demo, so a search finds different messages. A demo folder from an earlier version keeps its old history, so pass a new `--data-dir` to see only the new chat.

To try alerts, turn on notifications on your phone, write in a demo channel and lock the screen. One member answers within 3 seconds, and another mentions you 15 to 25 seconds after your last message.

### Arrange channels and private chats

You can now drag a channel or private chat to move it, pin it or put it back. On a touch screen, choose **Edit sidebar** first. Rearranging pins on one tab leaves the other tab’s pins in place.

When you [move a channel or private chat](chat.md#arrange-channels-and-private-chats), new conversations go to the bottom of that list in the order they arrive. You can switch a single network’s channels or all of **Direct messages** back to alphabetical order. Your pins stay in place.

### One list for all your pins

You can now [arrange pinned channels and private chats](chat.md#arrange-your-pins) together across networks. Muted pins stay in **Pinned**.

Pin a chat for the day and it goes back to its place when you unpin it. Pin it again and it returns to its spot among your pins. Closing a private chat also keeps its pin and position.

When you update the server, a few names may change places if your devices sorted them differently. Updated apps follow the same order.

If you roll back, [restore the backup you took before upgrading](upgrading.md#restart-and-check-the-clients). If you run the older server on the upgraded database, moves you make there can disappear the next time you upgrade.

### Switch conversations from the keyboard

In your browser and Rune, **Alt+↑** and **Alt+↓** now open the conversation above or below in the sidebar. To choose a message to reply to, use **Ctrl+↑** and **Ctrl+↓** instead. On Mac, switch with **Option** and choose a reply with **⌘** while the message box is empty.

Press **Shift+Esc** to [mark all as read](chat.md#keyboard-shortcuts). It keeps your draft and leaves muted conversations and server messages alone.

### Names from a relay

In a wide chat, a small icon now marks a name that comes through a relay, so “via” and the relay’s name no longer cut the name short. Point at the icon to see which relay it is.

### Phone alerts after a quiet day

A phone now keeps getting alerts when nobody mentions you in the first 24 hours after you turn on notifications. Before, its alerts stopped without a notice until you opened the app again.

### Use the same appearance on your other devices

Choose [**Share this device’s appearance**](chat.md#share-your-appearance-across-devices) in **Settings → Appearance** to give your other devices the same theme, color mode, accents, chat font and text size. Each device keeps any settings you’ve already changed there.

For larger text on your laptop, set **Text size** to **This device only** before changing it. You can still share your theme and chat font. Choose [**Use shared default**](chat.md#keep-one-setting-on-this-device) to follow the shared text size again.

### Keep your appearance on a shared computer

On an updated server, the web and desktop apps remember your colors and text settings separately for each account. If you’ve customized blabbrr, [choose whether to keep those settings](chat.md#keep-your-appearance-after-an-update) the next time chat opens.

### Choose a font for chat

You can now [preview a chat font](chat.md#choose-a-chat-font) in **Settings → Appearance** and keep it when you switch themes. Your sidebar and menus keep the theme’s font. **Text size** moved here from **Interface**.

### One text font for the themes

Themes now share Meridian’s text font: the system font on Apple devices and Inter on most others, with Recursive kept for the blabbrr name. CS Office, Napster, Perpetuity, Phosphor, Spreadsheet, Spreadsheet Classic and The Matrix keep their own fonts, and code text looks the same as before.

### Drafts during an update

An open browser tab no longer reloads while you have a draft, a message that is still sending or an open dialog. It shows **blabbrr was updated** instead, and reloads once you choose **Reload** or have nothing left to lose.

### Versions

Start the server or Rune with `--version` to see which build you have, for example for a bug report. A build that cannot read the Git tags, such as one from a source archive, says `dev`.

`blabbrr list-users` now also shows which versions of Rune and the phone clients each user is signed in with. The apps send only their name and version, and the server stores them in `data/auth.db` with the sign-in and deletes them with it.

If your app and your server are ever too far apart, blabbrr now says which of the two needs an update.

### Refused commands

When an IRC server refuses a command, its server messages now show which command it refused and the server’s own reason, for example `NICK: Nickname is reserved`. Before, you saw a number and a general sentence from blabbrr.

### Signed macOS app

The macOS disk image is now signed with an Apple Developer ID and notarized. It opens without the warning that macOS cannot verify it, and later updates keep you signed in without another Keychain prompt.

The disk image now opens with a picture that shows where to drag blabbrr to install it.

### Choose which notices and private chats count as mentions

After a server update, sign-in notices and other network notices leave **Mentions**. You can still read them in the network window and find them in **Everywhere**. Personal invitations stay in **Mentions**.

Use the network menu to [include matching notices](chat.md#choose-what-appears-in-mentions) on that network. You can also exclude a private chat from **Mentions** and keep its unread count. Both choices apply to your history and sync across devices.

### Mentions you have read

A mention is now marked as read once you see it, for example when you open it from **Mentions** or a notification. Before, it stayed unread until you scrolled to the bottom of the conversation. Other messages in the conversation stay unread.

### Newer servers

From this version on, chat keeps working when a newer server sends something your app does not know yet. Where a wrong guess could delete, upload or expose something, blabbrr asks you to update instead.

### S3-compatible uploads

Both clients passed upload tests with Cloudflare R2 and Versity S3 Gateway, but live uploads to AWS S3 remain untested.

Add an S3-compatible bucket in **Settings → Uploads**. With external uploads enabled, allow `s3` if you restrict providers. The server signs a five-minute upload URL and keeps the secret access key. Each device sends files directly to the bucket. Files can be public before Send and after a failed upload. See [bucket permissions, CORS and expiration](uploads.md#host-files-in-an-s3-compatible-bucket).

### Run commands on connect

In **Edit network**, turn on [Run commands on connect](chat.md#run-commands-on-connect) to run `/mode`, `/msg`, `/oper` and `/sajoin` in order after sign-in, even with every client closed. The list starts off on each network. Automatic `/oper` needs separate permission to save and reuse your operator password. Manual `/oper` stays temporary.

### Close a private chat from the sidebar

You can now close a private chat while you read another conversation. Point to the chat and choose **×**, or swipe left and tap **Close**. Closing it clears its unread count on all devices and keeps its history.

### Close several private chats

In [Manage direct messages](chat.md#close-several-private-chats), filter by network or nickname and select chats across several networks. You can include pins, unread chats and drafts. Check the totals before you close them. A message that arrives in the meantime keeps its chat open and unread.

### Delete a conversation

Choose **Delete conversation and history…** in the menu of a channel or private chat, or under a hidden conversation in [Settings → Storage](storage.md#manage-message-history), to remove it and all its messages from the server. blabbrr leaves the channel first, and the web and desktop apps drop the conversation at once, while the phone apps need their next update to do so. If you go back to an earlier version of blabbrr before it finishes removing the messages, that version shows the conversation again as closed until you upgrade.

### Invite commands

In **Edit network**, enter the bot’s nick and message without `/msg`, for example `Gate invite`. blabbrr skips saved rows that start with a slash and tells you which row to fix in the server tab.

### Breaking changes

#### Password sign-in needs HTTPS from other devices

The web client and Rune now send your blabbrr password only over HTTPS, or over HTTP to `127.0.0.1` or `[::1]` on the same machine. This covers signing in, creating the first account and changing your password. Plain HTTP stops working from other devices, at `http://localhost` and over VPN or tunnel addresses such as `http://100.x.y.z:7478`. The server does not redirect HTTP to HTTPS.

Devices already signed in stay signed in until their session ends. OpenID Connect, `http://127.0.0.1` locally, an SSH tunnel to `127.0.0.1` and `./blabbrr create-user` keep working.

Before upgrading, set up HTTPS for other devices using [Access from other devices](installation.md#access-from-other-devices). In Rune, change the saved server address with **Change server** on its sign-in screen.

#### File uploads require explicit opt-in

`blabbrr serve` and `blabbrr demo` now start with file uploads off on both new and upgraded servers.

- **Off by default.** When uploads stay off, blabbrr rejects new uploads and returns `404` for existing `/uploads/` links. blabbrr has no read-only mode for older links.
- **Files and caches.** Existing files stay on disk in `uploads/`. blabbrr still counts them in storage totals and budgets, and `storage backup` still copies them. Browsers, proxies and devices that already opened a link can keep cached copies.
- **Update both clients first.** Update the web client and Rune on every device before re-enabling uploads. Older clients still send files without the new confirmation prompts.
- **Opt back in.** Set `--uploads-enabled` or `BLABBRR__UPLOADS_ENABLED=true` and keep a positive `--upload-limit` or `BLABBRR__UPLOAD_LIMIT` (default `25` MB). Setting `--upload-limit 0` or `BLABBRR__UPLOAD_LIMIT=0` overrides the opt-in in both `serve` and `demo`.
- **Restore existing links.** Keep the same file hostname, prefix, server address, `--base-url` and `--public-url` (including any subpath such as `https://example.com/blabbrr/`) to restore existing upload links when you enable uploads.

See [Use the chat hostname](uploads.md#use-the-chat-hostname) for a single-host proxy example. Rolling back can enable new uploads by default and make old files public again even at a zero limit.

#### Optional dedicated file hostname

Set [`--uploads-url`](uploads.md#host-files-on-a-separate-hostname) or `BLABBRR__UPLOADS_URL` to share files without including the chat address in links. This requires a separate explicit `--public-url` for chat and leaves hosting off until you opt in.

Switching hosts breaks old file links. Update proxy rules, monitors and saved Rune addresses before restarting. Only the configured chat hostname and port will reach chat, even when file hosting is off.

### Direct external uploads

Enable direct uploads to Chibisafe v7 and Zipline 4.8.4 with `--external-uploads-enabled` or `BLABBRR__EXTERNAL_UPLOADS_ENABLED=true` (default `false`), separate from built-in limits. Optionally restrict providers with `--external-upload-providers` or `BLABBRR__EXTERNAL_UPLOAD_PROVIDERS` (`chibisafe`, `zipline`, `s3` and `gofile`). Add named destinations in **Settings → Uploads** with an upload-only API key for Chibisafe or a token from a dedicated limited account for Zipline, then approve each device before upload. blabbrr never posts links or retries failed uploads automatically. See [External uploads](uploads.md#external-uploads) for token access, custom domains, privacy and CORS proxy requirements.

### Gofile uploads

Add [Gofile](uploads.md#gofile) in **Settings → Uploads** without an API key. Servers that enable external uploads without a provider allowlist now include `gofile`. Each upload creates a separate public download page with no guaranteed lifetime. Signed-in devices reuse one guest account.

If Zipline returns a link outside the Public file URL, both clients warn that the file can already be public and point to that setting.

### File uploads in chat

Each device now asks you to approve the upload destination. With an updated server and client, a change to the built-in file address or configuration revision stops the upload before storage and prompts you again with your draft and file intact. Older clients omit the destination details, so the server cannot check their approval. If local storage is unavailable or an older server cannot report its public address, blabbrr asks each time. The web client and Rune now [clean static JPEG, PNG and WebP images](uploads.md#images-and-metadata) on your device and give each copy a random filename. Both ask you to confirm each original image or video they recognize and can miss renamed or unusual formats.

In the web client and Rune, you can cancel a file upload or choose the file again to retry after a lost reply. The file may already be public in either case, and only Send shares the link in chat.

If the connection drops after the host saves your file, your browser can repeat the upload and leave two copies even if you see one link and no warning.

### HEIC photos

The web client and Rune now [clean HEIC stills](uploads.md#images-and-metadata) on your device using your image upload settings. If you use a reverse proxy, make sure it serves the bundled `.wasm` files.

### Image upload settings

In **Settings → Uploads**, choose **Optimized** or **Original resolution** for pasted and dropped images across all your devices. You can change the optimized format, quality and longest edge. The default stays WebP at quality 85 and up to 2048 px.

If JPEG would remove transparency, choose a cleaned PNG or cancel. The paperclip still lets you override the mode once. See [Images and metadata](uploads.md#images-and-metadata) for formats and size limits.

Update the server before changing image settings. If you roll back to an older server and edit any preference, the server resets your image choices to the defaults.

### Keep the desktop app in the tray

Rune can keep running after you close its window. Under **Settings → Interface → Closing the window**, choose **Keep in the tray** (the menu bar on macOS). Closing the window then hides it, and notifications keep arriving. Click the icon to bring the window back, or right-click it to mute notification sounds or quit.

Quitting stays the default. Closing still quits when you are signed out or when the desktop shows no tray icon, as GNOME does without an extension. If the tray disappears while the window is hidden, the window comes back.

### Unread chat on the desktop icon

Rune now marks its tray icon while chat waits in rooms you have not muted. A pale dot means unread messages and a red dot means mentions or private messages. The tooltip says how many mentions are waiting.

The taskbar button, or the Dock icon on macOS, shows the number of mentions. On Linux this needs blabbrr's desktop entry installed and a task manager or dock that shows launcher counts, such as KDE Plasma or Dash to Dock.

### Messages sent through soju

On networks without IRC message tags, blabbrr now confirms your message as soon as soju echoes it and saves it once. Earlier duplicates stay in your history.

### Desktop window size

Rune now reopens at the size it had when you last used it, and maximized if you left it maximized. It saves the size when the window loses focus, hides or quits. If the saved size no longer fits on any display, Rune shrinks the window to fit. Full screen is not saved. The size is local to each computer and stays in `desktop.json` with the other desktop settings.

### A title bar of its own on Linux

On Linux, Rune can replace the desktop’s title bar with its own strip: Back and Forward arrows, a Jump to field and the window buttons. Under **Settings → Interface → Title bar**, choose **blabbrr**, then restart the app. The system title bar stays the default.

The arrows step through the conversations you opened, like the mouse side buttons, and dim when there is nowhere to go. The strip follows the text size, and the sidebar leaves out its own Jump to row while the strip shows.

With its own title bar the window has square corners and no drop shadow, so blabbrr outlines it unless it is maximized. Start Rune with `RUNE_LINUX_FRAME=0` to keep the system title bar whatever the setting says.
