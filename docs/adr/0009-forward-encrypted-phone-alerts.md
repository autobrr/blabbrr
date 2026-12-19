# Forward phone alerts through a relay that cannot read them

Apple and Google accept push for an app only from its publisher, so a self-hosted blabbrr server cannot notify the official phone apps itself. The relay verifies the signature in the Web Push request against the public key the phone bound to its address and forwards the ciphertext. The phone decrypts it. Each account's key carries its own allowance and block status, so accounts on the same server can use the relay independently without registering the server.

Phone notifications depend on a service the project runs. It sees device tokens, public push keys and timing. Forwarding readable alerts would expose chat to the relay. The publisher must keep its provider keys private.
