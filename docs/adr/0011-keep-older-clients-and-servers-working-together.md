# Keep older clients and servers working together

Rune and the phone clients update separately from the server, so either side can be the older one. An API version number would rise with almost every change to the server, and each rise would lock people out of chat. The server only adds to its API instead, and it lists each feature that came after the first stable release. A native client hides what its server does not list, and chat keeps working. Two minimum versions in `internal/compat/compat.json`, raised by hand, mark where support ends. The internal target is 12 months in both directions, and a security problem can end support earlier.

Only the shared session compares versions. It does so before it accepts chat events, retries a waiting message or registers for push, so a client never half works with a server it cannot use. A wrong verdict locks someone out, so anything unclear counts as unknown and opens chat: a version it cannot read, a `dev` build, a timeout or a 404 from a proxy. The newer features stay hidden until the server has listed them. Only blabbrr's own 404 shows that a server is older than the check.

Every sign-in and reconnect of a native client costs one more request. Each new feature needs a name, and a released field can never change its meaning. The web client skips the check, because its server serves it.
