# Initialize the first user independently of authentication

A server can have a blabbrr user without a local password. With a sign-in provider configured, startup creates the first user, an admin called `blabbrr`, before anyone visits. A self-hoster can configure OpenID Connect, or a hosting service can provision an instance, and the first visitor never chooses who owns the server. `create-user` refuses to create that first user while the provider is on.

Data that arrives before the first user exists, such as a single-user folder from an older build or an import, goes to the tenant the first user will own. The first user takes that tenant once. Deleting a user retires their id in the same transaction and records their folder for removal, which startup retries, so a later first user never opens a deleted user's data. Later users, added with `create-user` or provisioned at their first provider sign-in, start with an empty tenant.

Only the passwordless owner that startup creates on a new installation is marked as a bootstrap owner, which the first provider identity may claim under auto-provisioning. An owner that the single-user migration moved over carries no mark, because missing sessions do not show that nobody owns it. An admin pins its identity instead.
