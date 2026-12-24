# Share files

Use the paperclip beside the message box, paste a file or drop it into a channel or private chat. The web client and Rune upload the file and insert a link at the cursor. If you switch chats, the link goes at the end of the draft in the original chat.

Choose where to host files. Both options start turned off and work independently.

- [Host files on blabbrr](#built-in-file-hosting) using the [chat hostname](#use-the-chat-hostname) or a [separate hostname](#host-files-on-a-separate-hostname).
- [Upload directly to another service](#external-uploads) using Chibisafe v7, Zipline, Gofile or an S3-compatible bucket.

## Before attaching a file

After approval, attaching, pasting or dropping an ordinary file uploads it immediately. Treat files as public. Anyone with the link can open it without signing in, even before you press Send. Send posts the link to IRC. Clearing the draft leaves the file public. Removing a file cannot recall cached or saved copies.

If you cancel an upload, sign out during a transfer or lose the server’s reply, the file may already be public. After a lost reply, **Choose again** opens the file picker so you can retry.

In **Settings → Uploads**, choose **Set as default** for pasted and dropped files on all your devices. This leaves queued files and device approvals unchanged. To choose a destination for one batch, open the paperclip menu and select **Choose files**.

Until you set a default, blabbrr asks where to upload when several destinations are ready. It can use the only ready destination after you approve it. If your saved default is removed, disabled or unavailable, blabbrr asks every time, even with only one alternative. A one-time choice leaves the saved default unchanged.

### Approve a destination

For built-in hosting, the web client and Rune show the chat server and public file address before the first upload. If an older server cannot report its public address, you’ll see a warning before every upload. Each device saves its own approval for that server, chat path, account and destination. If local storage is unavailable, blabbrr asks each time.

If the public file address or hosting configuration revision differs from what you approved, the server stores nothing and your device keeps the draft and file while it asks again. Update both the server and your clients for this protection, since the server still accepts uploads from older clients without destination details, even on a dedicated file hostname.

The web client stores approvals in the browser’s local storage under keys starting with `blabbrr.upload.`. Rune stores hashes of the destination key and configuration revision in the `upload-approvals` directory beside `desktop.json`.

### Images and metadata

Current web and Rune clients clean static HEIC, JPEG, PNG and WebP images on your device before upload. Choose your defaults in **Settings → Uploads**. They apply to pasted and dropped images on all devices signed in to your account.

- **Optimized** (the default) saves a WebP at quality 85 with a longest edge of 2048 px. You can choose WebP, JPEG or PNG and a longest edge of 1024, 2048 or 4096 px. Smaller images keep their size. WebP and JPEG offer quality 70, 85 or 95. PNG is lossless.
- **Original resolution** saves a full-size lossless PNG.

If JPEG would remove transparency, choose **Use PNG** or **Cancel**. If your device cannot save the chosen format, you can use another cleaned format when available, review the warning for **Original file** or cancel. These choices leave your defaults unchanged.

Both modes apply orientation, convert colors to sRGB, rebuild the image without source metadata, save HDR photos using the standard-range primary image without a gain map and assign a random filename. Update the web client and Rune on every device after upgrading. Older clients still upload original files without cleaning.

Safari and Rune on macOS use the system HEIC decoder. Rune on Linux includes a decoder. Browsers without HEIC support load one on demand, so your web server must serve the bundled `.wasm` files. For HEIC sequences and HDR photos without a standard-range primary image, choose **Original file** or **Cancel**.

When choosing a cleanable image from the file picker, select **Optimized**, **Original resolution**, **Original file** or **Cancel**. In the paperclip dialog, you can also pick **Optimized**, **Original resolution** or **Original file** for images in the next paste or drop in that chat only. That choice clears after that paste or drop, when you switch chats, sign out or choose **Cancel**. Choosing **Original file** shows a warning for each file. Confirm to upload the original bytes with the selected filename and metadata unchanged.

Cleaning applies only to static HEIC, JPEG, PNG and WebP images up to 50 MiB, up to 16384 px wide or tall and at most 50 million pixels in total. Animated images, other image formats, videos and images that exceed these limits or cannot be cleaned safely prompt per file to upload the **Original file** or **Cancel**. Clients recognize images and videos from the filename, the first 512 bytes and the file type if available, and can miss renamed or unusual files and upload them without cleaning or prompting. Each client checks the server’s per-file upload limit (25 MiB by default) against the prepared output, so large full-size photos saved as lossless PNG may not fit under the default limit.

Wait until Rune finishes uploading before you edit the file. Rune reads from the open file as it uploads, so later edits can become part of the upload. Documents, videos, original files and other uncleaned files keep their filenames and metadata, and the server may replace spaces and special characters in the filename. Check the filename and remove sensitive metadata before attaching any uncleaned file. Removing image metadata alone can leave document properties, video location tracks and identifying details visible in the image itself.

## Built-in file hosting

`blabbrr serve` and `blabbrr demo` start with built-in file hosting off on both new and upgraded servers. When hosting stays off, blabbrr refuses new uploads and returns `404` for existing upload links. blabbrr has no read-only mode for older links.

Existing files in each user's `uploads` folder stay on disk when uploads are off. blabbrr still counts them in storage totals and budgets, and `storage backup` still includes them. Browsers, proxies and devices that already opened a link can keep cached copies.

Update the web client and Rune on every device before re-enabling uploads. Older clients may send original files without cleaning or confirmation.

Enable uploads explicitly with `--uploads-enabled` or `BLABBRR__UPLOADS_ENABLED=true`, and keep a positive `--upload-limit` or `BLABBRR__UPLOAD_LIMIT`. The per-file limit defaults to `25` MiB. Setting `--upload-limit 0` or `BLABBRR__UPLOAD_LIMIT=0` keeps uploads off and overrides `--uploads-enabled` and `BLABBRR__UPLOADS_ENABLED=true` in both `serve` and `demo`. Starting the server with uploads on at the same file address and path restores existing links.

File links include a random, unguessable part. Images, video, audio and text open in the browser. blabbrr serves HTML and SVG as plain text. Other files download.

- blabbrr stores files in `data/users/<id>/uploads` and never deletes them. Delete a file's folder to take it offline. Browsers that already opened the link may keep their copy.
- Links use the address you opened blabbrr at. If others cannot reach it (LAN, VPN or desktop `localhost`), set `--public-url` or `BLABBRR__PUBLIC_URL` to the whole address they use, with any path, such as `https://chat.example.com/` or `https://example.com/blabbrr/`.

## Use the chat hostname

Leave `--uploads-url` unset to serve files from the same hostname as chat. This single-host example serves blabbrr under `/blabbrr/` with a `25` MiB file limit.

```sh
./blabbrr serve \
  --base-url /blabbrr/ \
  --public-url https://example.com/blabbrr/ \
  --secure-cookies \
  --uploads-enabled \
  --upload-limit 25
```

Match that subpath and file limit in nginx, with separate rate limits for `POST /api/uploads` and `GET /uploads/`. Drop `/blabbrr` from the `location` paths, `--base-url` and `--public-url` if you serve blabbrr at the domain root.

```nginx
# Place limit_req_zone in the http block
limit_req_zone $binary_remote_addr zone=blabbrr_upload:10m rate=10r/m;
limit_req_zone $binary_remote_addr zone=blabbrr_download:10m rate=30r/m;

# Add these locations to the existing HTTPS server block

location = /blabbrr/api/uploads {
    client_max_body_size 25m;
    limit_req zone=blabbrr_upload burst=5 nodelay;
    limit_req_status 429;
    proxy_pass http://127.0.0.1:7478;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
}

location /blabbrr/uploads/ {
    limit_req zone=blabbrr_download burst=20 nodelay;
    limit_req_status 429;
    proxy_pass http://127.0.0.1:7478;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
}

location /blabbrr/ {
    proxy_buffering off;
    proxy_read_timeout 1h;
    proxy_pass http://127.0.0.1:7478;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
}
```

## Host files on a separate hostname

Use a dedicated file hostname to keep your chat address out of public links.

**Switching hosts breaks previously posted links.** blabbrr cannot redirect old links or rewrite messages on IRC. Keep the old address if you need those links to work. Files stay on disk and still count towards storage totals and backups.

### Configure blabbrr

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

### Configure your reverse proxy

Keep the web listener private. Forward the original `Host` including any nondefault port. blabbrr ignores forwarded-host headers. Only the chat host serves the app, API and OpenID Connect. The file host accepts only GET and HEAD under the download path. Reject unknown names and keep file links out of access logs.

Both examples allow 25 MiB uploads and limit download requests by client IP. Adjust both paths and limits to match your server. If another proxy sits in front, configure trusted proxies so the limits count individual clients.

#### nginx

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

#### Caddy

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

### Monitor chat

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

## External uploads

Set `--external-uploads-enabled` or `BLABBRR__EXTERNAL_UPLOADS_ENABLED=true` to enable direct uploads. Restrict providers with a comma-separated allowlist in `--external-upload-providers` or `BLABBRR__EXTERNAL_UPLOAD_PROVIDERS` (`chibisafe`, `zipline`, [`s3`](#host-files-in-an-s3-compatible-bucket) and [`gofile`](#gofile)). Omitting it includes future services. A blank list, empty entry or unknown service prevents startup even with external uploads off. Disabled destinations stay in Settings so you can remove them. A zero local limit still permits external uploads.

Add named destinations in **Settings → Uploads**.

- **Chibisafe** takes an upload-only API key, an HTTPS upload URL (clients append `/api/v1/upload`) and an HTTPS public file URL (plus the stored filename).
- **Zipline** takes an account token, an HTTPS upload URL (clients append `/api/upload`), and an optional HTTPS public file URL. If you leave the public file URL blank, blabbrr uses the upload origin. You must enter a public file URL whenever Zipline returns links on a different address from the upload URL. This applies when Zipline uses a default domain, or when only your devices can reach the upload URL, for example `https://zipline.example.ts.net/`. Only the devices that upload have to reach the upload URL, while everyone who opens the links must reach the public file URL. In Zipline, set `CORE_DEFAULT_DOMAIN` to any custom public domain such as `files.example.com`, and set `CORE_RETURN_HTTPS_URLS=true` for HTTPS links.

  An origin alone accepts both the default `/u/` route in Zipline and files served at the root. For another file route, include that path in the public file URL, because clients accept only HTTPS file links under the approved public base. If the public file URL is wrong, Zipline still uploads the file and makes it public, and blabbrr leaves the link out of the draft. To fix this, delete the file in Zipline and correct the public file URL in blabbrr. A link can open a preview page with a download button. Because a normal Zipline token grants full account access, use a dedicated limited account.
- **S3** uses a [bucket and a separate public read address](#host-files-in-an-s3-compatible-bucket). The server signs uploads and keeps the secret access key.
- **[Gofile](#gofile)** needs only a name. Each file gets a public download page with no guaranteed lifetime.

Destinations work across your account. To save a key or token or upload externally, connect to blabbrr over HTTPS or use a loopback address (`127.0.0.1` or `[::1]`). blabbrr encrypts keys and tokens. The server operator can access them. Signed-in devices can receive Chibisafe keys, Zipline tokens and Gofile guest tokens. Changing either URL clears the saved credential and requires new approval.

Approve each destination on each device before the first upload. blabbrr never posts links or retries failed uploads automatically. If a connection drops, the file may already be public. Check the destination before trying again because your browser can upload the file twice even if you see one link and no warning. The service operator sets file limits, allowed types and expiry. The provider sees your IP address, and web `Origin` headers may reveal your chat host.

Chibisafe and Zipline web uploads require readable successful CORS responses from the service or its proxy, with `POST` and `OPTIONS` allowing your chat origin plus `X-API-Key` for Chibisafe or `Authorization` for Zipline (sent as the raw token on multipart `POST /api/upload`). Clients reject redirects.

## Gofile

External uploads are off by default. To allow Gofile, enable external uploads (`--external-uploads-enabled` or `BLABBRR__EXTERNAL_UPLOADS_ENABLED=true`) and either leave the provider allowlist unset or include `gofile` in `--external-upload-providers` or `BLABBRR__EXTERNAL_UPLOAD_PROVIDERS`.

Add a named Gofile destination in **Settings → Uploads**. You can have one per account. No API key is required. Your device uploads directly over HTTPS to `https://upload.gofile.io/uploadfile`. Gofile sees your IP address, and a browser may reveal your chat origin.

blabbrr saves an encrypted guest token on your server so devices signed in to your account reuse the same guest account. The server operator can read the token. Each upload creates a new, separate public folder. Anyone with the link can open the `gofile.io` download page before you press Send, and uploaded files have no guaranteed lifetime.

If the guest account expires, edit the destination in **Settings → Uploads**, select **Reset guest account**, choose **Save** and retry the upload manually. Resetting the guest account does not delete old files. If saving the guest token fails, blabbrr keeps the link and warns you. Signing out, resetting the account or disabling Gofile during an upload can discard the link while the file remains public.

## Host files in an S3-compatible bucket

Built-in hosting needs no bucket. To upload directly to your own S3-compatible bucket, enable external uploads (`--external-uploads-enabled` or `BLABBRR__EXTERNAL_UPLOADS_ENABLED=true`) and allow `s3` when using `--external-upload-providers` or `BLABBRR__EXTERNAL_UPLOAD_PROVIDERS`.

### Bucket permissions

Use a dedicated bucket for blabbrr uploads.

- Grant the upload credentials `PutObject` only on that bucket. Do not grant read, list or delete permissions to the upload key.
- Grant public read access for `GetObject` only and keep bucket listing disabled so visitors cannot list uploaded objects.

### Destination settings

Add the bucket in **Settings → Uploads** with these values.

- **S3 endpoint URL** uses the HTTPS endpoint origin only, without the bucket name or path.
- **Bucket** uses a lowercase bucket name.
- **Region** uses the bucket region, or `auto` for R2.
- **Addressing style** defaults to **Path** (`host/bucket/key`). Choose **Virtual-hosted** for `bucket.host/key`. Virtual-hosted style does not allow dotted bucket names.
- **Public file URL** uses a separate public HTTPS base address for downloads, including any path prefix.
- **Credentials** take an access key ID, a secret access key and an optional session token. blabbrr encrypts them on the server and replaces all three together whenever you update keys.

Changing either URL, the bucket, the region or the addressing style clears the saved keys and requires new approval on each device.

### Direct uploads, signing and privacy

Clients upload directly to the bucket with a single `PUT` request up to 5 GiB. Your storage provider may allow less.

For each upload, the blabbrr server picks a random object key and signs `Content-Length`, `Content-Type` and `Content-Disposition` for 5 minutes. Only JPEG, PNG, WebP, GIF, AVIF, MP4, WebM, MP3 and FLAC files with matching media types and extensions are marked to open inline. Other attachments download. The server cannot inspect the bytes. Serve files on an isolated origin that preserves these headers.

During that 5-minute window, the signed upload URL can be reused to overwrite the same object. The signed URL includes the access key ID and the session token if set, never the secret access key. Keep query strings out of bucket, CDN and reverse proxy logs so presigned upload URLs and tokens are not stored there.

Uploaded files may become public before you press Send and can remain public if an upload fails or you cancel it. blabbrr never posts links or retries failed uploads automatically.

### Bucket CORS

Browser uploads require a bucket CORS rule allowing `PUT` from your exact chat origin, including any nondefault port and excluding the path, with `Content-Type` and `Content-Disposition` allowed.

```json
[
  {
    "AllowedOrigins": ["https://chat.example.org"],
    "AllowedMethods": ["PUT"],
    "AllowedHeaders": ["Content-Type", "Content-Disposition"]
  }
]
```

CORS does not grant permission to write or read objects.

### Lifecycle expiration

Configure bucket lifecycle expiration separately from chat history. Expiring objects breaks links in older and saved messages. Adjust the day count and rule format to match your provider.

```json
{
  "Rules": [
    {
      "ID": "expire-uploads",
      "Status": "Enabled",
      "Filter": {},
      "Expiration": {
        "Days": 30
      }
    }
  ]
}
```
