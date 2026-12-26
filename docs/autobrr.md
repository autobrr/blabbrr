# Send live announcements to autobrr

blabbrr can share its direct IRC connection with one autobrr client per network. The listener is off by default. autobrr can read new channel messages but cannot send commands upstream or fetch history. A full queue, a failed history write or a delay of more than two seconds closes the feed. A reconnect starts with live announcements. Anything missed stays out of autobrr.

If the network uses soju, [switch it to direct IRC](irc.md#switch-from-soju-to-direct-irc) first. On a server with several users, pass `--user NAME` to the grant and revoke commands.

## Share a network

1. Disable the network in autobrr. In blabbrr, connect directly to the IRC server and join the channels. Keep invite commands and channel keys in blabbrr.
2. Start blabbrr with a private TLS listener. This example assumes both programs run on the same host and autobrr trusts the certificate for `localhost`.

   ```sh
   ./blabbrr serve --autobrr-listen 127.0.0.1:6698 \
     --autobrr-cert /path/to/cert.pem --autobrr-key /path/to/key.pem
   ```

   When the certificate files are renewed, new connections use them without a restart.

3. In a second terminal, grant access using the network and channel names saved in blabbrr. Use the same `--data-dir` as the server. Copy the password printed once by this command.

   ```sh
   ./blabbrr autobrr grant 'My network' '#announce' '#pre'
   ```

4. In autobrr, edit the disabled network. Keep the original IRC server, port, nick and indexer channels. Turn on **Bouncer**, enter `localhost:6698` and enable TLS with certificate verification. Paste the new password into **Network password**, set **Identification** to **NONE** and turn off bot mode. Clear saved invite commands and channel keys.
5. Check the saved bouncer address before enabling the network. A blank address makes autobrr connect to the original server. Check that the channels reach **Monitoring**.

## Change or revoke access

Run `./blabbrr autobrr revoke 'My network'` to stop sharing. Running `grant` again replaces that network's password and channel list.

Changing your nick or NickServ password keeps the grant as long as the saved **Account** field stays the same, even across a restart. If **Account** is blank, NickServ may use your nick to choose an account. Revoke the grant first if you intend to switch accounts that way.

Changing **Account**, the server address, TLS setting, upstream or server password revokes access, as does removing a granted channel. Resetting your blabbrr password revokes all your autobrr grants.

The web and desktop clients ask before saving a change that revokes a grant or leaving a channel autobrr reads. Cancel to keep monitoring, or confirm to end access to all the granted channels on that network. If your client cannot show the confirmation, make the change in the updated web client.

## Restore a lost grant

Restarting or upgrading blabbrr cannot recover a deleted grant. Run the grant command again with every channel autobrr should read on that network. Copy the new password into **Network password** in autobrr and check that the channels reach **Monitoring**.
