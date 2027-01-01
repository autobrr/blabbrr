# Phone notifications

The push relay is in development. Closed-app alerts need a release of the server and phone app that supports them, and a running relay.

Turn on **Settings → Notifications** on your phone and allow notifications when the phone asks. Your server needs no extra setting, relay account or Apple or Google key.

Your server waits three seconds before sending an alert. Reading the message during that time cancels the alert. So does [excluding the private chat or turning off network notices in Mentions](chat.md#choose-what-appears-in-mentions). Personal invitations still count. Muted conversations and Do Not Disturb work the same way as in the browser.

## While you use another device

While you’re active on one device, alerts to your other devices wait until you’re away, for up to five minutes. Reading the message cancels them. The device you’re using isn’t held back.

You count as active for two minutes after you last used the keyboard, mouse or touchscreen. The desktop app notices when you work in other windows, and locking the screen counts as away at once. A browser tab only notices input in blabbrr itself, so it stays active until the two minutes are up.

To stop other devices from waiting, choose **Settings → Notifications → Send alerts to other devices → Right away**. The server and the app you’re using both need a release with this setting.

## How alerts travel

Your server encrypts the alert for your phone and sends it to `push.blabbrr.app`. The relay checks the server’s signature and passes the encrypted alert to Apple or Google. Your phone decrypts it.

A later mention in the same conversation can replace a waiting alert. Tap the alert on iPhone to jump to the message. If the phone can’t decrypt it, you’ll see “Someone mentioned you.” Reading elsewhere won’t immediately clear an alert already on your lock screen. When you return to the iPhone app it clears alerts for messages you’ve read.

## Free limits

All phones signed in to one account share **60 alerts in a rolling minute** and **1,000 per day**. The day starts at midnight UTC. A mention accepted for two phones uses two alerts. A failed send uses none. Each account has its own allowance, even when several accounts use the same server.

If you reach a limit, **Settings → Notifications** shows why alerts paused and when they can resume. The relay turns away further alerts until there’s room again. It doesn’t save them for later. The messages stay in your chat.

## If an alert is missing

- **Notifications work only while the app is open.** Update your blabbrr server and the phone app, then reopen the app.
- **The notification service can’t be reached.** Check your connection and reopen the app. If chat works, the relay or your phone’s push service may be down. Your server tries once more after five seconds when a send gets no answer or the service reports an outage.
- **Permission is off.** Allow notifications for blabbrr in your phone’s settings.

Browser alerts use the browser’s push service. Desktop alerts come from the live connection and appear at once, without the three-second wait. The desktop app skips the conversation you’re reading. Neither uses the phone relay or counts toward its limits.

## Privacy

The privacy policy for the phone apps and the push relay is at [blabbrr.app/privacy](https://blabbrr.app/privacy).

[Read the relay code and the protocol](../relay/README.md).
