# Initialize the account independently of authentication

An installation can have a blabbrr account without a local password. Creating it at startup lets a self-hoster configure OpenID Connect or a hosting service provision an instance before the first visit, so the first visitor never chooses who owns the account.
