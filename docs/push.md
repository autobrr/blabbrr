# Phone notifications

The push relay is in development. Closed-app alerts need a release of the server and phone app that supports them, and a running relay.

Turn on **Settings → Notifications** on your phone and allow notifications when the phone asks. Your server needs no extra setting, relay account or Apple or Google key.

When someone mentions you, your server waits three seconds. Reading through the mention in that time cancels the alert. Muted conversations and Do Not Disturb work the same way as in the browser. Your server encrypts the alert for your phone and sends it to `push.blabbrr.app`. The relay checks the server’s signature and passes the encrypted alert to Apple or Google. Your phone decrypts it.

A later mention in the same conversation can replace a waiting alert. Tap the alert on iPhone to jump to the message. If the phone can’t decrypt it, you’ll see “Someone mentioned you.” Reading elsewhere won’t immediately clear an alert already on your lock screen. When you return to the iPhone app it clears alerts for messages you’ve read.

## Free limits

All phones signed in to one account share **60 alerts in a rolling minute** and **1,000 per day**. The day starts at midnight UTC. A mention accepted for two phones uses two alerts. A failed send uses none. Each account has its own allowance, even when several accounts use the same server.

If you reach a limit, **Settings → Notifications** shows why alerts paused and when they can resume. The relay turns away further alerts until there’s room again. It doesn’t save them for later. The messages stay in your chat.

## If an alert is missing

- **Notifications work only while the app is open.** Update your blabbrr server and the phone app, then reopen the app.
- **The notification service can’t be reached.** Check your connection and reopen the app. If chat works, the relay or your phone’s push service may be down. Your server tries once more after five seconds when a send gets no answer or the service reports an outage.
- **Permission is off.** Allow notifications for blabbrr in your phone’s settings.

Browser alerts use the browser’s push service. Desktop alerts come from the live connection and appear at once, without the three-second wait. The desktop app skips the conversation you’re reading. Neither uses the phone relay or counts toward its limits.

## Push relay privacy policy

**Draft for maintainer approval before launch.** This policy covers the relay at `push.blabbrr.app`. It applies when you enable phone notifications.

Your phone gives the relay its Apple or Google delivery token and your account’s public push key. The relay gives the phone a random push address and a secret for managing it. The phone gives your blabbrr server that address and the information needed to encrypt alerts. Your server never gets the relay management secret. The private key for reading the alerts stays on your phone.

The relay sees when an alert arrives, its encrypted size, its priority, how long to try delivery and a short code that groups alerts for the same conversation. It sees the public signing key and the server’s push headers, including its software version, operating system and processor type. It can tell which phones use the same account. **The relay cannot read the sender’s nickname, the conversation name or the message.**

Your server confirms each phone with the relay, so that a phone without alerts isn’t removed after 24 hours. It sends a confirmation after the phone registers, after a password change and when the server starts. It tries again if one fails. With a confirmation, the relay sees the push address, the public signing key, the server’s IP address, the time and the same software version, operating system and processor type header that an alert carries. A confirmation carries no alert, conversation or grouping code, and the relay contacts neither Apple nor Google. Before it sends one, your server checks that the phone is still registered and signed in, so the relay learns that this was true a moment earlier.

Apple or Google receives the device token, app identifier, delivery settings, grouping code and encrypted alert. Apple also receives the generic fallback text. Your phone’s notification settings control what people can see on your lock screen.

Every request to the relay passes through Cloudflare, which ends the encrypted connection before the relay. Cloudflare sees what the relay sees, plus the IP address of each phone and server that connects. It sees the device token when a phone registers. It cannot read alerts, because they stay encrypted for your phone.

| What the relay keeps | Why and for how long |
| --- | --- |
| Random address ID, hash of the management secret, phone platform, delivery token, account public key, registration time, revision number and last used UTC day | To deliver alerts and let your phone update or remove its registration. The last used day is the day of the latest accepted alert or confirmation, without saying which. It is all that the relay writes to disk about a confirmation. The relay deletes the row when it receives a removal request or the provider says the token is gone. It removes a registration after 60 days without an accepted alert or confirmation, or after 24 hours if it has received neither. Cleanup runs at startup and hourly. |
| Public push key, last active day, daily count, time and counts for the last minute of activity, block status | To enforce the limits. Activity replaces the counters. After the last phone leaves, the relay drops an unblocked key once the last active day and the following UTC day have passed. A blocked key stays until a maintainer unblocks it and the same cleanup rule applies. |
| Phone registration IP address and request count | To limit registrations. These stay in memory for at most about two minutes. |
| Server IP address (the first 64 bits for IPv6), account public push key and a count for each | To limit how many registrations confirmations can keep. The relay notes these for a registration’s first confirmation on a UTC day, unless an alert was already accepted that day. They stay in memory for at most about an hour. |
| Daily totals of accepted alerts, refusals at the limit and failed sends, plus the number of active keys per server version and country | To measure use and plan capacity. The relay counts a key on its first successful send of the UTC day. These totals have no key, phone or address attached and are kept indefinitely. |

If the relay can’t save a delivery result, it pauses new sends. Until storage recovers or the process stops, it holds the unfinished counter updates in memory. These include the address ID and revision, account public key, result, time, version and country. They contain no alert content or device token.

When an alert arrives, the relay looks up the sending server’s country in a local database in memory. It uses `ZZ` if it has no match. It doesn’t do this for a confirmation. It doesn’t write IP addresses to disk, send them to a lookup service, store alerts or keep a log of individual sends. It keeps the most recent success and failure times for each provider in memory until restart.

Turn off notifications or sign out to remove the registration. The app deletes the keys for reading alerts at once, even if it can’t reach the relay. It may keep the push address and the management secret until the relay confirms the removal, so that it can try again later. If removal never reaches the relay, the unused registration expires as described above. The proposed backup policy keeps encrypted daily copies for up to seven days. A deleted registration can remain in those copies until they expire.

[Read the relay code and the protocol](../relay/README.md).
