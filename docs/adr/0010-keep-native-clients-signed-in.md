# Keep native clients signed in until sign-out or a password change

A chat app that signs out by itself also stops its alerts, so a native client whose person chose to stay signed in gets a lasting sign-in. Creating the first account in Rune counts as that choice, because its form has no checkbox. It ends on sign-out, a password change, a disabled user or a sign-in method that is no longer allowed. A browser keeps 30 days, because people sign in on computers they share.

The client asks with `lasting`, and the server refuses when the request carries `Origin` or `Sec-Fetch-Site`. A browser adds these itself and page scripts cannot remove them. `Blabbrr-Client` plays no part, because a page script can set it. Someone who holds the password can still get a lasting sign-in with another HTTP client, which gives them nothing that the password does not.

The session row holds a date 50 years ahead instead of a flag. Every check on a session stays the same for both kinds, and the cookie's `Max-Age` fits in 32 bits.

A session that is left behind would now last as long, so two requests at once must not leave one. The server saves a sign-in only while its user is enabled and the password is the one it was made with, and refuses a password change from a device that has signed out. A native client lets a pending password change finish before it sends its sign-out, because one that arrives later would end the old session and leave the renewed one on the server. It waits at most one second, since a sign-out has to end within two seconds even when the server stops answering.

A request that is under way while the password changes can be refused, and its 401 can arrive after the new cookie. The server therefore deletes the refused session and leaves the cookie alone, because clearing it would remove the new one from the device and leave its session on the server. A cookie without a session does nothing.

One case can still leave a renewed session on the server: the answer to a password change is lost, or it takes longer than that wait and the person signs out. A sign-out then carries the old cookie, and the device does not save the new one. Without its cookie nobody can open chat with such a session, but alerts to that device can continue. It ends when the password changes again.

A provider confirms a person only at sign-in, as in [ADR 0002](0002-provider-availability.md). blabbrr keeps no provider token that could show whether the provider's session is still valid, and an outage must not stop alerts. Removing a person at the provider therefore leaves their native clients signed in until an admin resets the password.
