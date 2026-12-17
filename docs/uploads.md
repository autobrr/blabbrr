# Host files on a separate hostname

Use a dedicated file hostname to keep your chat address out of public links. For a single hostname, leave `--uploads-url` unset and follow [Share files](../README.md#share-files).

**Switching hosts breaks previously posted links.** blabbrr cannot redirect old links or rewrite messages on IRC. Keep the old address if you need those links to work. Files stay on disk and still count towards storage totals and backups.

## Configure blabbrr

Point the DNS records for `files.example.org` at the public reverse proxy. Keep `chat.example.org` reachable by your chat users only. Give each name its own TLS certificate so that the public certificate does not list the chat hostname. A shared IP or public DNS records can still associate the two sites.

```sh
./blabbrr serve \
  --base-url /team/irc/ \
  --public-url https://chat.example.org/team/irc/ \
  --uploads-url https://files.example.org/pub/ \
  --secure-cookies --uploads-enabled --upload-limit 25
```

The equivalent URL settings are `BLABBRR__BASE_URL`, `BLABBRR__PUBLIC_URL` and `BLABBRR__UPLOADS_URL`. File links start with `https://files.example.org/pub/uploads/`. The optional file prefix is independent of the chat path. Use plain paths without credentials, query strings, fragments, escapes, repeated slashes or dot segments.

The file URL requires HTTPS and a different hostname from the explicit chat URL, even on another port. The URL alone never enables hosting. With hosting off or a zero limit, the file host stays reserved and returns 404, including for previously uploaded files.

## Configure your reverse proxy

Keep the web listener private. Forward the original `Host` including any nondefault port. blabbrr ignores forwarded-host headers. Only the chat host serves the app, API and OpenID Connect. The file host accepts only GET and HEAD under the download path. Reject unknown names and keep file links out of access logs.

Both examples allow 25 MiB uploads and limit download requests by client IP. Adjust both paths and limits to match your server. If another proxy sits in front, configure trusted proxies so the limits count individual clients.

### nginx

Place these blocks inside `http`. Use `$http_host` to retain the port.

```nginx
limit_req_zone $binary_remote_addr zone=downloads:10m rate=30r/m;

server {
    listen 443 ssl default_server;
    ssl_reject_handshake on;
    return 404 "404 page not found\n";
}

server {
    listen 443 ssl;
    server_name chat.example.org;
    ssl_certificate /etc/tls/chat.pem;
    ssl_certificate_key /etc/tls/chat.key;

    location /team/irc/ {
        client_max_body_size 25m;
        proxy_set_header Host $http_host;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_buffering off;
        proxy_read_timeout 1h;
        proxy_pass http://127.0.0.1:7478;
    }
    location / { return 404 "404 page not found\n"; }
}

server {
    listen 443 ssl;
    server_name files.example.org;
    ssl_certificate /etc/tls/files.pem;
    ssl_certificate_key /etc/tls/files.key;
    access_log off;
    default_type text/plain;

    location ~ ^/pub/uploads/ {
        if ($request_method !~ ^(GET|HEAD)$) { return 404 "404 page not found\n"; }
        limit_req zone=downloads burst=20 nodelay;
        limit_req_status 429;
        proxy_set_header Host $http_host;
        proxy_pass http://127.0.0.1:7478;
    }
    location / { return 404 "404 page not found\n"; }
}
```

### Caddy

This example uses Caddy with the `github.com/mholt/caddy-ratelimit` module. Build with `xcaddy build v2.11.9 --with github.com/mholt/caddy-ratelimit@v0.1.0`. Caddy forwards the incoming Host to the HTTP upstream by default.

```caddyfile
{
    auto_https disable_redirects
}

https://chat.example.org {
    tls /etc/tls/chat.pem /etc/tls/chat.key
    handle /team/irc/* {
        request_body {
            max_size 25MiB
        }
        reverse_proxy 127.0.0.1:7478
    }
    respond "404 page not found" 404
}

https://files.example.org {
    tls /etc/tls/files.pem /etc/tls/files.key
    @downloads {
        method GET HEAD
        path /pub/uploads/*
    }
    handle @downloads {
        route {
            rate_limit {
                zone downloads {
                    key {remote_host}
                    events 30
                    window 1m
                }
            }
            reverse_proxy 127.0.0.1:7478
        }
    }
    respond "404 page not found" 404
}

https:// {
    respond "404 page not found" 404
}
```

## Monitor chat

Before shutdown and after restart, check both the web page and setup endpoint at the active chat address. Use the full base path. Expect HTTP 200, the app HTML and setup JSON with the expected sign-in mode. On an initialized server check `setupRequired: false` and, when using OpenID Connect, `oidcAvailable: true`.

Update saved Rune addresses, LAN bookmarks, Tailscale aliases, tunnels and uptime monitors. Only the configured chat hostname and port work in dedicated mode. Case, a trailing DNS dot and the URL scheme’s default port are equivalent. HTTPS uses 443 even if blabbrr receives HTTP from the proxy.

For a TLS proxy on loopback, keep the hostname in the URL so TLS uses the matching server name. Omit `--resolve` to check through DNS. For a direct HTTP listener, supply the original Host. If chat uses a nondefault port such as 8443, include it in the URL, the resolve entry and the Host header.

```sh
for path in /team/irc/ /team/irc/api/auth/check-setup; do
    curl -fsS --max-time 10 --resolve chat.example.org:443:127.0.0.1 \
        "https://chat.example.org$path"
    curl -fsS --max-time 10 -H 'Host: chat.example.org' \
        "http://127.0.0.1:7478$path"
    curl -sS --max-time 10 -o /dev/null -w '%{http_code}\n' \
        "http://127.0.0.1:7478$path"
done
```

The last request checks the wrong Host. Expect 404 for both paths in dedicated mode.

## Before attaching a file

The web client and Rune show the chat server and public file address before the first upload. If an older server cannot report its public address, you’ll see a warning before every upload. Each device saves its own approval for that server, chat path, account and destination. For built-in hosting the public read address identifies the configuration. blabbrr asks again when a client learns that address changed or when local storage is unavailable.

If you change the public file address, pause uploads until clients refresh. Otherwise the server can publish a file at the new address before an open client knows it changed.

The web client stores approvals in the browser’s local storage under keys starting with `blabbrr.upload.`. Rune stores hashes of the destination key and configuration revision in the `upload-approvals` directory beside `desktop.json`.

After approval, attaching, pasting or dropping an ordinary file uploads it immediately. Anyone with the link can open it before you press Send. Send posts the link to IRC. Clearing the draft leaves the file public. Removing a file cannot recall cached or saved copies.

For each file a client recognizes as an image or video, choose **Original file** to upload it with its metadata or **Cancel** to skip it. The clients check the filename, the first 512 bytes and the file type if available. They can miss renamed or unusual files and upload them without that prompt.

Wait until Rune finishes uploading before you edit the file. Rune reads from the open file as it uploads, so later edits can become part of the upload. Neither client strips metadata, and the server may replace spaces and special characters in the filename. Check the filename and remove sensitive metadata before attaching. Stripping EXIF alone can leave document properties, video location tracks and identifying details in the image itself.

## Planning bucket CORS

Built-in hosting needs no bucket. For a future S3-compatible destination, this example allows browser uploads from the chat origin, including any nondefault port and excluding the path. It allows the signed content type and disposition headers. External bucket uploads are still under development.

```json
[
  {
    "AllowedOrigins": ["https://chat.example.org"],
    "AllowedMethods": ["PUT"],
    "AllowedHeaders": ["Content-Type", "Content-Disposition"]
  }
]
```

CORS does not grant permission to write or read objects. Scope write permissions to the upload prefix and plan expiration separately from chat history. Expiration also affects links in saved messages.
