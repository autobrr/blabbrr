# Initialize the first user independently of authentication

A server can have a blabbrr user without a local password. With a sign-in provider configured, startup creates the first user, an admin called `blabbrr`, before anyone visits. A self-hoster can configure OpenID Connect, or a hosting service can provision an instance, and the first visitor never chooses who owns the server. `create-user` refuses to create that first user while the provider is on.

Data that arrives before the first user exists, such as a single-user folder from an older build or an import, goes to the tenant the first user will own. Later users, added with `create-user` or provisioned at their first provider sign-in, start with an empty tenant.
