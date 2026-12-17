use reqwest::{Client, Url, redirect::Policy};
use serde_json::{Value, json};
use std::{
    env,
    fs::{self, OpenOptions},
    io::Write,
    os::unix::fs::OpenOptionsExt,
    path::Path,
    time::{Duration, Instant, SystemTime, UNIX_EPOCH},
};

fn build_rune_upload_client() -> Result<Client, String> {
    Client::builder()
        .no_proxy()
        .redirect(Policy::none())
        .connect_timeout(Duration::from_secs(6))
        .build()
        .map_err(|e| format!("failed to build reqwest client: {e}"))
}

fn redact_secret(text: &str, secret: &str) -> String {
    let mut out = text.to_string();
    if !secret.is_empty() {
        out = out.replace(secret, "[REDACTED_KEY]");
    }
    if let Some(pos) = out.find("key=") {
        let rest = &out[pos + 4..];
        let end = rest
            .find(|c: char| matches!(c, '&' | ' ' | '"' | '\'' | ')'))
            .unwrap_or(rest.len());
        out.replace_range(pos + 4..pos + 4 + end, "[REDACTED_KEY]");
    }
    out
}

fn validate_public_url(
    raw: Option<&str>,
    allow_local_http: bool,
    allowed_hosts: &[&str],
    delete_url: Option<&str>,
) -> Value {
    let Some(raw) = raw.filter(|s| !s.is_empty()) else {
        return json!({ "ok": false, "reason": "missing URL" });
    };
    if raw
        .bytes()
        .any(|b| b < 0x20 || b == 0x7f || b.is_ascii_whitespace())
    {
        return json!({ "ok": false, "reason": "URL contains control characters or whitespace" });
    }
    let Ok(parsed) = Url::parse(raw) else {
        return json!({ "ok": false, "reason": "malformed URL" });
    };
    let host_str = parsed.host_str().unwrap_or("").to_ascii_lowercase();
    let is_local_http =
        allow_local_http && parsed.scheme() == "http" && matches!(host_str.as_str(), "127.0.0.1" | "localhost");
    if parsed.scheme() != "https" && !is_local_http {
        return json!({ "ok": false, "reason": format!("unexpected scheme: {}", parsed.scheme()) });
    }
    if !parsed.username().is_empty() || parsed.password().is_some() {
        return json!({ "ok": false, "reason": "URL contains embedded credentials" });
    }
    if !is_local_http && !allowed_hosts.contains(&host_str.as_str()) {
        return json!({ "ok": false, "reason": format!("unexpected host: {host_str}") });
    }
    if delete_url.is_some_and(|d| d == raw) {
        return json!({ "ok": false, "reason": "URL matches delete_url" });
    }
    if host_str == "ibb.co" {
        let segs: Vec<&str> = parsed.path().split('/').filter(|s| !s.is_empty()).collect();
        if segs.len() >= 2 {
            return json!({ "ok": false, "reason": "URL looks like an ibb.co management/delete link" });
        }
    }
    let host_with_port = match parsed.port() {
        Some(p) => format!("{host_str}:{p}"),
        None => host_str,
    };
    let path_shape = parsed
        .path()
        .split('/')
        .map(|seg| {
            if let Some((stem, ext)) = seg.rsplit_once('.')
                && !stem.is_empty()
                && ext.len() <= 5
                && ext.bytes().all(|b| b.is_ascii_alphanumeric())
            {
                format!("<token>.{ext}")
            } else if seg.len() >= 6
                && seg
                    .bytes()
                    .all(|b| b.is_ascii_alphanumeric() || b == b'_' || b == b'-')
            {
                "<token>".to_string()
            } else {
                seg.to_string()
            }
        })
        .collect::<Vec<_>>()
        .join("/");
    json!({
        "ok": true,
        "scheme": format!("{}:", parsed.scheme()),
        "host": host_with_port,
        "pathShape": path_shape,
    })
}

fn build_multipart_body(
    boundary: &str,
    fields: &[(&str, &str)],
    file_field: &str,
    filename: &str,
    mime: &str,
    file_bytes: &[u8],
) -> Vec<u8> {
    let mut body = Vec::with_capacity(file_bytes.len() + 512);
    for (k, v) in fields {
        let _ = write!(
            body,
            "--{boundary}\r\nContent-Disposition: form-data; name=\"{k}\"\r\n\r\n{v}\r\n"
        );
    }
    let safe_name = filename.replace(['"', '\r', '\n'], "_");
    let _ = write!(
        body,
        "--{boundary}\r\nContent-Disposition: form-data; name=\"{file_field}\"; filename=\"{safe_name}\"\r\nContent-Type: {mime}\r\n\r\n"
    );
    body.extend_from_slice(file_bytes);
    let _ = write!(body, "\r\n--{boundary}--\r\n");
    body
}

fn append_private_record(path: &str, record: &Value) -> Result<(), String> {
    if let Some(parent) = Path::new(path).parent() {
        fs::create_dir_all(parent).map_err(|e| format!("create private dir: {e}"))?;
    }
    let mut file = OpenOptions::new()
        .create(true)
        .append(true)
        .mode(0o600)
        .open(path)
        .map_err(|e| format!("open private file: {e}"))?;
    writeln!(file, "{}", record).map_err(|e| format!("write private file: {e}"))?;
    Ok(())
}

fn get_arg(args: &[String], flag: &str) -> Option<String> {
    args.iter()
        .position(|a| a == flag)
        .and_then(|i| args.get(i + 1))
        .cloned()
}

fn has_flag(args: &[String], flag: &str) -> bool {
    args.iter().any(|a| a == flag)
}

async fn cmd_upload(args: &[String]) -> i32 {
    let Some(endpoint) = get_arg(args, "--endpoint") else {
        eprintln!("missing --endpoint");
        return 2;
    };
    let Some(file_path) = get_arg(args, "--file") else {
        eprintln!("missing --file");
        return 2;
    };
    let Some(key_file) = get_arg(args, "--key-file") else {
        eprintln!("missing --key-file");
        return 2;
    };
    let key = match fs::read_to_string(&key_file) {
        Ok(s) => s.trim().to_string(),
        Err(e) => {
            eprintln!("failed to read --key-file: {e}");
            return 2;
        }
    };
    let file_bytes = match fs::read(&file_path) {
        Ok(b) => b,
        Err(e) => {
            eprintln!("failed to read --file: {e}");
            return 2;
        }
    };
    let filename = get_arg(args, "--filename").unwrap_or_else(|| {
        Path::new(&file_path)
            .file_name()
            .and_then(|n| n.to_str())
            .unwrap_or("probe.png")
            .to_string()
    });
    let mime = get_arg(args, "--mime").unwrap_or_else(|| "image/png".to_string());
    let key_in_query = has_flag(args, "--key-in-query");
    let expiration = get_arg(args, "--expiration");
    let name = get_arg(args, "--name");
    let timeout_ms: u64 = get_arg(args, "--timeout-ms")
        .and_then(|s| s.parse().ok())
        .unwrap_or(15_000);
    let abort_after_ms: Option<u64> = get_arg(args, "--abort-after-ms").and_then(|s| s.parse().ok());
    let allow_local_http = has_flag(args, "--allow-local-http");
    let private_out = get_arg(args, "--private-out");

    let mut target = match Url::parse(&endpoint) {
        Ok(u) => u,
        Err(e) => {
            eprintln!("invalid --endpoint: {e}");
            return 2;
        }
    };
    if target.scheme() != "https" && !allow_local_http {
        eprintln!("refusing non-HTTPS endpoint without --allow-local-http");
        return 2;
    }

    let mut fields: Vec<(&str, &str)> = Vec::new();
    if key_in_query {
        let mut qp = target.query_pairs_mut();
        qp.append_pair("key", &key);
        if let Some(exp) = expiration.as_deref() {
            qp.append_pair("expiration", exp);
        }
        if let Some(n) = name.as_deref() {
            qp.append_pair("name", n);
        }
    } else {
        fields.push(("key", &key));
        if let Some(exp) = expiration.as_deref() {
            fields.push(("expiration", exp));
        }
        if let Some(n) = name.as_deref() {
            fields.push(("name", n));
        }
    }

    let nanos = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_nanos())
        .unwrap_or(0);
    let boundary = format!("----blabbrr-imgbb-probe-{nanos}");
    let body = build_multipart_body(&boundary, &fields, "image", &filename, &mime, &file_bytes);
    let content_type = format!("multipart/form-data; boundary={boundary}");

    let client = match build_rune_upload_client() {
        Ok(c) => c,
        Err(e) => {
            eprintln!("{e}");
            return 1;
        }
    };

    let req = client
        .post(target)
        .header(reqwest::header::CONTENT_TYPE, content_type)
        .header(reqwest::header::CONTENT_LENGTH, body.len())
        .timeout(Duration::from_millis(timeout_ms))
        .body(body);

    let started = Instant::now();
    let send_future = req.send();
    let response_result = if let Some(ms) = abort_after_ms {
        tokio::select! {
            biased;
            _ = tokio::time::sleep(Duration::from_millis(ms)) => {
                let out = json!({
                    "client": "rune-reqwest",
                    "ok": false,
                    "aborted": true,
                    "abortReason": "interrupted-by-client",
                    "elapsedMs": started.elapsed().as_millis(),
                });
                println!("{}", serde_json::to_string_pretty(&out).unwrap());
                return 0;
            }
            res = send_future => res,
        }
    } else {
        send_future.await
    };

    let elapsed_ms = started.elapsed().as_millis();
    let response = match response_result {
        Ok(r) => r,
        Err(e) => {
            let out = json!({
                "client": "rune-reqwest",
                "ok": false,
                "aborted": false,
                "isTimeout": e.is_timeout(),
                "isConnect": e.is_connect(),
                "elapsedMs": elapsed_ms,
                "error": redact_secret(&e.to_string(), &key),
            });
            println!("{}", serde_json::to_string_pretty(&out).unwrap());
            return 0;
        }
    };

    let status = response.status().as_u16();
    let set_cookie_count = response.headers().get_all(reqwest::header::SET_COOKIE).iter().count();
    let acao = response
        .headers()
        .get("access-control-allow-origin")
        .and_then(|v| v.to_str().ok())
        .map(str::to_string);
    let content_type_resp = response
        .headers()
        .get(reqwest::header::CONTENT_TYPE)
        .and_then(|v| v.to_str().ok())
        .map(str::to_string);

    if (300..400).contains(&status) {
        let loc_host = response
            .headers()
            .get(reqwest::header::LOCATION)
            .and_then(|v| v.to_str().ok())
            .and_then(|l| Url::parse(l).ok())
            .and_then(|u| u.host_str().map(str::to_string));
        let out = json!({
            "client": "rune-reqwest",
            "ok": false,
            "httpStatus": status,
            "redirectRejected": true,
            "redirectLocationHost": loc_host,
            "elapsedMs": elapsed_ms,
        });
        println!("{}", serde_json::to_string_pretty(&out).unwrap());
        return 0;
    }

    let raw_text = match response.text().await {
        Ok(t) => t,
        Err(e) => {
            let out = json!({
                "client": "rune-reqwest",
                "ok": false,
                "httpStatus": status,
                "unreadableResponse": true,
                "warning": "Failed reading response body; the file may still be public on the host.",
                "error": redact_secret(&e.to_string(), &key),
                "elapsedMs": elapsed_ms,
            });
            println!("{}", serde_json::to_string_pretty(&out).unwrap());
            return 0;
        }
    };

    let parsed_json: Value = match serde_json::from_str(&raw_text) {
        Ok(v) => v,
        Err(e) => {
            let out = json!({
                "client": "rune-reqwest",
                "ok": false,
                "httpStatus": status,
                "unreadableResponse": true,
                "warning": "Response was not valid JSON; if bytes reached ImgBB, the file may still be public.",
                "error": redact_secret(&e.to_string(), &key),
                "elapsedMs": elapsed_ms,
            });
            println!("{}", serde_json::to_string_pretty(&out).unwrap());
            return 0;
        }
    };

    let success = parsed_json.get("success").and_then(Value::as_bool) == Some(true);
    let data = parsed_json.get("data").and_then(Value::as_object);
    if !success || data.is_none() {
        let err_msg = parsed_json
            .pointer("/error/message")
            .and_then(Value::as_str)
            .or_else(|| parsed_json.get("status_txt").and_then(Value::as_str))
            .unwrap_or("upload rejected");
        let err_code = parsed_json
            .pointer("/error/code")
            .or_else(|| parsed_json.get("status_code"))
            .or_else(|| parsed_json.get("status"))
            .cloned()
            .unwrap_or(Value::Null);
        let out = json!({
            "client": "rune-reqwest",
            "ok": false,
            "httpStatus": status,
            "unreadableResponse": false,
            "responseContentType": content_type_resp,
            "accessControlAllowOrigin": acao,
            "setCookieCount": set_cookie_count,
            "providerError": {
                "code": err_code,
                "message": redact_secret(err_msg, &key),
            },
            "elapsedMs": elapsed_ms,
        });
        println!("{}", serde_json::to_string_pretty(&out).unwrap());
        return 0;
    }

    let data = data.unwrap();
    let delete_url = data.get("delete_url").and_then(Value::as_str);
    let direct_url = data
        .get("url")
        .and_then(Value::as_str)
        .or_else(|| data.get("image").and_then(|i| i.get("url")).and_then(Value::as_str));
    let display_url = data.get("display_url").and_then(Value::as_str);
    let viewer_url = data.get("url_viewer").and_then(Value::as_str);
    let image_url = data.get("image").and_then(|i| i.get("url")).and_then(Value::as_str);

    let direct_check = validate_public_url(direct_url, allow_local_http, &["i.ibb.co"], delete_url);
    let viewer_check = validate_public_url(viewer_url, allow_local_http, &["ibb.co", "imgbb.com"], delete_url);
    let display_check = validate_public_url(display_url, allow_local_http, &["i.ibb.co"], delete_url);

    let delete_url_host = delete_url
        .and_then(|d| Url::parse(d).ok())
        .and_then(|u| u.host_str().map(str::to_string));

    if let Some(path) = private_out.as_deref() {
        let priv_record = json!({
            "client": "rune-reqwest",
            "keyPlacement": if key_in_query { "query" } else { "form" },
            "uploadedBytes": file_bytes.len(),
            "expiration": expiration,
            "privateLinks": {
                "url": direct_url,
                "display_url": display_url,
                "url_viewer": viewer_url,
                "delete_url": delete_url,
            }
        });
        if let Err(e) = append_private_record(path, &priv_record) {
            eprintln!("warning: {e}");
        }
    }

    let direct_valid = direct_check.get("ok").and_then(Value::as_bool) == Some(true);
    let out = json!({
        "client": "rune-reqwest",
        "ok": (200..300).contains(&status) && direct_valid,
        "keyPlacement": if key_in_query { "query" } else { "form" },
        "httpStatus": status,
        "responseContentType": content_type_resp,
        "accessControlAllowOrigin": acao,
        "setCookieCount": set_cookie_count,
        "uploadedBytes": file_bytes.len(),
        "directUrlValid": direct_valid,
        "directUrlSummary": direct_check,
        "viewerUrlValid": viewer_check.get("ok").and_then(Value::as_bool) == Some(true),
        "viewerUrlSummary": viewer_check,
        "displayUrlValid": display_check.get("ok").and_then(Value::as_bool) == Some(true),
        "displayMatchesDirect": direct_url.is_some() && direct_url == display_url,
        "imageUrlMatchesTopUrl": direct_url.is_some() && direct_url == image_url,
        "hasDeleteUrl": delete_url.is_some(),
        "deleteUrlHost": delete_url_host,
        "deleteUrlDistinctFromPublic": delete_url.is_some() && delete_url != direct_url && delete_url != viewer_url && delete_url != display_url,
        "reportedMeta": {
            "width": data.get("width"),
            "height": data.get("height"),
            "size": data.get("size"),
            "expiration": data.get("expiration"),
            "mime": data.get("image").and_then(|i| i.get("mime")),
            "extension": data.get("image").and_then(|i| i.get("extension")),
        },
        "elapsedMs": elapsed_ms,
    });
    println!("{}", serde_json::to_string_pretty(&out).unwrap());
    0
}

async fn cmd_fetch(args: &[String]) -> i32 {
    let url = if let Some(path) = get_arg(args, "--url-file") {
        match fs::read_to_string(&path) {
            Ok(s) => s.trim().to_string(),
            Err(e) => {
                eprintln!("failed to read --url-file: {e}");
                return 2;
            }
        }
    } else if let Some(u) = get_arg(args, "--url") {
        u
    } else {
        eprintln!("missing --url or --url-file");
        return 2;
    };

    let expected_bytes = get_arg(args, "--expected-file").and_then(|p| fs::read(p).ok());
    let client = match build_rune_upload_client() {
        Ok(c) => c,
        Err(e) => {
            eprintln!("{e}");
            return 1;
        }
    };
    let started = Instant::now();
    let res = match client
        .get(&url)
        .timeout(Duration::from_secs(15))
        .send()
        .await
    {
        Ok(r) => r,
        Err(e) => {
            let out = json!({
                "client": "rune-reqwest-signed-out-get",
                "ok": false,
                "error": e.to_string(),
                "elapsedMs": started.elapsed().as_millis(),
            });
            println!("{}", serde_json::to_string_pretty(&out).unwrap());
            return 0;
        }
    };

    let status = res.status().as_u16();
    let redirect_host = res
        .headers()
        .get(reqwest::header::LOCATION)
        .and_then(|v| v.to_str().ok())
        .and_then(|l| Url::parse(l).ok())
        .and_then(|u| u.host_str().map(str::to_string));
    let content_type = res
        .headers()
        .get(reqwest::header::CONTENT_TYPE)
        .and_then(|v| v.to_str().ok())
        .map(str::to_string);
    let content_disposition = res
        .headers()
        .get(reqwest::header::CONTENT_DISPOSITION)
        .and_then(|v| v.to_str().ok())
        .map(str::to_string);
    let cache_control = res
        .headers()
        .get(reqwest::header::CACHE_CONTROL)
        .and_then(|v| v.to_str().ok())
        .map(str::to_string);
    let set_cookie_count = res.headers().get_all(reqwest::header::SET_COOKIE).iter().count();
    let body = res.bytes().await.unwrap_or_default();
    let exact_match = expected_bytes.as_ref().map(|exp| exp.as_slice() == body.as_ref());
    let magic = if body.len() >= 8 && &body[..4] == b"\x89PNG" {
        "png"
    } else if body.len() >= 12 && &body[..4] == b"RIFF" && &body[8..12] == b"WEBP" {
        "webp"
    } else if body.len() >= 3 && &body[..3] == b"\xff\xd8\xff" {
        "jpeg"
    } else if body.len() >= 6 && (&body[..6] == b"GIF89a" || &body[..6] == b"GIF87a") {
        "gif"
    } else if body.starts_with(b"<!") || body.starts_with(b"<html") || body.starts_with(b"<HTML") {
        "html"
    } else {
        "other"
    };

    let out = json!({
        "client": "rune-reqwest-signed-out-get",
        "ok": (200..300).contains(&status),
        "httpStatus": status,
        "redirectLocationHost": redirect_host,
        "contentType": content_type,
        "contentDisposition": content_disposition,
        "cacheControl": cache_control,
        "setCookieCount": set_cookie_count,
        "byteLength": body.len(),
        "magic": magic,
        "exactByteMatch": exact_match,
        "elapsedMs": started.elapsed().as_millis(),
    });
    println!("{}", serde_json::to_string_pretty(&out).unwrap());
    0
}

#[tokio::main(flavor = "current_thread")]
async fn main() {
    let args: Vec<String> = env::args().collect();
    let code = match args.get(1).map(String::as_str) {
        Some("upload") => cmd_upload(&args[2..]).await,
        Some("fetch") => cmd_fetch(&args[2..]).await,
        _ => {
            eprintln!("Usage: imgbb-rune-probe <upload|fetch> [flags]");
            2
        }
    };
    std::process::exit(code);
}
