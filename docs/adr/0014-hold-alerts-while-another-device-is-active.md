# Hold alerts to other devices while one is active

A mention used to reach every device three seconds later unless it was read, so a phone buzzed beside the computer its owner was typing on. The server now knows which sign-in sessions have an active client. When the three seconds are up it alerts those sessions' devices and holds the rest until nobody is active, the message is read or five minutes pass. A held alert is late, never dropped, so a client that wrongly keeps reporting activity costs minutes and not the alert.

The rule compares sessions instead of device types. Browsers and phones share one push path, and a web user's own desktop alert must not wait because they are at that desktop.

A client is active while its device had input in the last two minutes and is not locked. The desktop client asks the system, because someone who works in another window is still at the computer. A page sees only its own input, so a background tab goes idle after two minutes. Attached clients would have been simpler to count, but desktop clients stay connected all day and every phone alert would then be late.

Events flow one way, so a client reports with a request that names the connection from its snapshot. A report lasts 150 seconds and clients repeat it each minute, which covers a sleeping laptop whose connection has not closed yet. A closed connection counts for 15 more seconds so that a short reconnect releases nothing. Activity stays in memory. It is never saved or sent to IRC or the push relay, and auto away still follows attached clients. A client that does not report leaves alerts at three seconds.

Waiting alerts also live in memory. The server sends them when it stops, but a crash loses them.
