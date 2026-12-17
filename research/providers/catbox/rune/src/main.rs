use reqwest::{header, redirect::Policy, Client};
use ring::digest;
use serde::Serialize;
use std::{
    env, fs,
    os::unix::fs::OpenOptionsExt,
    path::PathBuf,
    time::{Duration, SystemTime, UNIX_EPOCH},
};
use url::Url;

#[derive(Debug, Serialize)]
#[serde(rename_all = "camelCase")]
struct RetrievalCheck {
    status: u16,
    content_type: Option<String>,
    set_cookie_present: bool,
    location_present: bool,
    content_length: usize,
    size_matches: bool,
    sha256_matches: bool,
}

#[derive(Debug, Serialize)]
#[serde(rename_all = "camelCase")]
struct SanitizedOutcome {
    client: &'static str,
    mode: &'static str,
    outcome: &'static str,
    http_status: Option<u16>,
    readable: bool,
    reason: Option<String>,
    body_preview: Option<String>,
    set_cookie_present: bool,
    location_present: bool,
    payload_bytes: usize,
    retrieval: Option<RetrievalCheck>,
    #[serde(skip_serializing_if = "Option::is_none")]
    mock_url: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    mock_filename: Option<String>,
}

#[derive(Debug, Serialize)]
#[serde(rename_all = "camelCase")]
struct PrivateRecord {
    timestamp_unix: u64,
    mode: &'static str,
    payload_bytes: usize,
    payload_sha256: String,
    outcome: &'static str,
    http_status: Option<u16>,
    url: Option<String>,
    filename: Option<String>,
    retrieval: Option<RetrievalCheck>,
}

fn is_loopback(url: &Url) -> bool {
    matches!(
        url.host_str(),
        Some("127.0.0.1") | Some("localhost") | Some("[::1]") | Some("::1")
    )
}

fn validate_catbox_url(
    raw_body: &str,
    expected_origin: &str,
    expected_prefix: &str,
) -> Result<(String, String), &'static str> {
    let trimmed = raw_body.trim();
    if trimmed.is_empty() {
        return Err("empty_body");
    }
    if trimmed.bytes().any(|b| b < 0x20 || b == 0x7f) {
        return Err("control_or_multiline");
    }
    let parsed = Url::parse(trimmed).map_err(|_| "not_a_url")?;
    let expected = Url::parse(expected_origin).map_err(|_| "bad_expected_origin")?;
    if parsed.scheme() != expected.scheme() {
        return Err("unexpected_scheme");
    }
    if !parsed.username().is_empty() || parsed.password().is_some() {
        return Err("embedded_credentials");
    }
    if parsed.origin() != expected.origin() {
        return Err("unexpected_origin");
    }
    if parsed.query().is_some() || parsed.fragment().is_some() {
        return Err("unexpected_query_or_fragment");
    }
    let Some(remainder) = parsed.path().strip_prefix(expected_prefix) else {
        return Err("unexpected_path_prefix");
    };
    if remainder.is_empty()
        || remainder.contains('/')
        || remainder.contains("..")
        || !remainder
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || matches!(b, b'_' | b'-' | b'.'))
    {
        return Err("unexpected_filename_shape");
    }
    Ok((parsed.to_string(), remainder.to_string()))
}

fn sanitize_header_value(raw: &str) -> String {
    raw.chars()
        .filter(|c| !matches!(c, '"' | '\r' | '\n' | '\0'))
        .collect()
}

fn build_multipart_upload(
    boundary: &str,
    userhash: Option<&str>,
    filename: &str,
    mime: &str,
    file_bytes: &[u8],
) -> Vec<u8> {
    let mut body = Vec::with_capacity(file_bytes.len() + 512);
    body.extend_from_slice(format!("--{boundary}\r\n").as_bytes());
    body.extend_from_slice(b"Content-Disposition: form-data; name=\"reqtype\"\r\n\r\n");
    body.extend_from_slice(b"fileupload\r\n");

    if let Some(hash) = userhash
        && !hash.is_empty()
    {
        body.extend_from_slice(format!("--{boundary}\r\n").as_bytes());
        body.extend_from_slice(b"Content-Disposition: form-data; name=\"userhash\"\r\n\r\n");
        body.extend_from_slice(hash.as_bytes());
        body.extend_from_slice(b"\r\n");
    }

    let safe_name = sanitize_header_value(filename);
    let safe_mime = sanitize_header_value(mime);
    body.extend_from_slice(format!("--{boundary}\r\n").as_bytes());
    body.extend_from_slice(
        format!(
            "Content-Disposition: form-data; name=\"fileToUpload\"; filename=\"{safe_name}\"\r\n"
        )
        .as_bytes(),
    );
    body.extend_from_slice(format!("Content-Type: {safe_mime}\r\n\r\n").as_bytes());
    body.extend_from_slice(file_bytes);
    body.extend_from_slice(format!("\r\n--{boundary}--\r\n").as_bytes());
    body
}

fn build_multipart_delete(boundary: &str, userhash: &str, files: &str) -> Vec<u8> {
    let mut body = Vec::with_capacity(256);
    for (name, val) in [
        ("reqtype", "deletefiles"),
        ("userhash", userhash),
        ("files", files),
    ] {
        body.extend_from_slice(format!("--{boundary}\r\n").as_bytes());
        body.extend_from_slice(
            format!("Content-Disposition: form-data; name=\"{name}\"\r\n\r\n").as_bytes(),
        );
        body.extend_from_slice(val.as_bytes());
        body.extend_from_slice(b"\r\n");
    }
    body.extend_from_slice(format!("--{boundary}--\r\n").as_bytes());
    body
}

fn build_rune_client(timeout_secs: u64, user_agent: Option<&str>) -> Result<Client, reqwest::Error> {
    // Mirrors native/core/src/transport.rs uploader configuration:
    // no_proxy, no redirects, no cookies, rustls-tls.
    let mut builder = Client::builder()
        .no_proxy()
        .redirect(Policy::none())
        .connect_timeout(Duration::from_secs(6))
        .timeout(Duration::from_secs(timeout_secs));
    if let Some(ua) = user_agent {
        builder = builder.user_agent(ua);
    }
    builder.build()
}

async fn verify_signed_out_get(
    url: &str,
    expected_sha256: &str,
    expected_len: usize,
    user_agent: Option<&str>,
) -> Result<RetrievalCheck, String> {
    let client = build_rune_client(20, user_agent).map_err(|e| e.to_string())?;
    let resp = client.get(url).send().await.map_err(|e| e.to_string())?;
    let status = resp.status().as_u16();
    let content_type = resp
        .headers()
        .get(header::CONTENT_TYPE)
        .and_then(|v| v.to_str().ok())
        .map(ToOwned::to_owned);
    let set_cookie_present = resp.headers().contains_key(header::SET_COOKIE);
    let location_present = resp.headers().contains_key(header::LOCATION);
    let bytes = resp.bytes().await.map_err(|e| e.to_string())?;
    let actual_sha = hex::encode(digest::digest(&digest::SHA256, &bytes));
    Ok(RetrievalCheck {
        status,
        content_type,
        set_cookie_present,
        location_present,
        content_length: bytes.len(),
        size_matches: bytes.len() == expected_len,
        sha256_matches: actual_sha == expected_sha256,
    })
}

fn arg_val(args: &[String], flag: &str) -> Option<String> {
    args.iter()
        .position(|a| a == flag)
        .and_then(|i| args.get(i + 1))
        .cloned()
}

fn has_flag(args: &[String], flag: &str) -> bool {
    args.iter().any(|a| a == flag)
}

fn format_err_chain(e: &reqwest::Error) -> String {
    let mut parts = Vec::new();
    let mut cur: Option<&dyn std::error::Error> = Some(e);
    while let Some(err) = cur {
        parts.push(err.to_string());
        cur = err.source();
    }
    parts.join(" -> ")
}

#[tokio::main(flavor = "current_thread")]
async fn main() {
    let args: Vec<String> = env::args().collect();
    if args.len() < 2 {
        eprintln!("Usage: catbox-rune-harness <upload|delete> [options]");
        std::process::exit(2);
    }

    let subcmd = args[1].as_str();
    let endpoint_str = arg_val(&args, "--endpoint")
        .unwrap_or_else(|| "https://catbox.moe/user/api.php".to_string());
    let endpoint = Url::parse(&endpoint_str).unwrap_or_else(|e| {
        eprintln!("Invalid --endpoint URL: {e}");
        std::process::exit(2);
    });

    let live = has_flag(&args, "--live");
    let authorized = has_flag(&args, "--authorized");
    if !is_loopback(&endpoint) && !(live && authorized) {
        eprintln!(
            "Refusing non-loopback request without both --live and --authorized after explicit owner approval."
        );
        std::process::exit(2);
    }

    let user_agent = arg_val(&args, "--user-agent");
    let userhash = env::var("CATBOX_USERHASH").ok().filter(|v| !v.is_empty());
    let boundary = format!(
        "----BlabbrrCatboxEval{}",
        SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap_or_default()
            .as_nanos()
    );

    match subcmd {
        "upload" => {
            let file_path = arg_val(&args, "--file").unwrap_or_else(|| {
                eprintln!("Missing --file <path>");
                std::process::exit(2);
            });
            let filename =
                arg_val(&args, "--filename").unwrap_or_else(|| "eval-sample.png".to_string());
            let mime = arg_val(&args, "--mime").unwrap_or_else(|| "image/png".to_string());
            let expected_origin = arg_val(&args, "--expected-read-origin")
                .unwrap_or_else(|| "https://files.catbox.moe".to_string());
            let expected_prefix =
                arg_val(&args, "--expected-read-prefix").unwrap_or_else(|| "/".to_string());
            let verify_get = has_flag(&args, "--verify-get");
            let print_mock_url = has_flag(&args, "--print-url-for-mock") && is_loopback(&endpoint);
            let private_out = arg_val(&args, "--private-out").map(PathBuf::from);
            let timeout_secs: u64 = arg_val(&args, "--timeout-secs")
                .and_then(|s| s.parse().ok())
                .unwrap_or(20);

            let file_bytes = fs::read(&file_path).unwrap_or_else(|e| {
                eprintln!("Failed to read --file: {e}");
                std::process::exit(2);
            });
            let sha256 = hex::encode(digest::digest(&digest::SHA256, &file_bytes));
            let payload_bytes = file_bytes.len();

            let body = build_multipart_upload(
                &boundary,
                userhash.as_deref(),
                &filename,
                &mime,
                &file_bytes,
            );
            let client = build_rune_client(timeout_secs, user_agent.as_deref())
                .expect("build reqwest client");
            let mode = if userhash.is_some() {
                "account"
            } else {
                "anonymous"
            };

            let resp = client
                .post(endpoint.clone())
                .header(
                    header::CONTENT_TYPE,
                    format!("multipart/form-data; boundary={boundary}"),
                )
                .header(header::CONTENT_LENGTH, body.len())
                .body(body)
                .send()
                .await;

            let (mut out, raw_url, raw_filename) = match resp {
                Err(e) => (
                    SanitizedOutcome {
                        client: "rune",
                        mode,
                        outcome: if e.is_timeout() {
                            "timeout"
                        } else {
                            "network_error"
                        },
                        http_status: None,
                        readable: false,
                        reason: Some(if e.is_timeout() {
                            "timeout".to_string()
                        } else {
                            format!("transport_error: {}", format_err_chain(&e))
                        }),
                        body_preview: None,
                        set_cookie_present: false,
                        location_present: false,
                        payload_bytes,
                        retrieval: None,
                        mock_url: None,
                        mock_filename: None,
                    },
                    None,
                    None,
                ),
                Ok(r) => {
                    let status = r.status().as_u16();
                    let set_cookie_present = r.headers().contains_key(header::SET_COOKIE);
                    let location_present = r.headers().contains_key(header::LOCATION);
                    if (300..400).contains(&status) {
                        (
                            SanitizedOutcome {
                                client: "rune",
                                mode,
                                outcome: "redirect_rejected",
                                http_status: Some(status),
                                readable: true,
                                reason: Some("redirect_not_allowed".to_string()),
                                body_preview: None,
                                set_cookie_present,
                                location_present,
                                payload_bytes,
                                retrieval: None,
                                mock_url: None,
                                mock_filename: None,
                            },
                            None,
                            None,
                        )
                    } else {
                        let text = r.text().await.unwrap_or_default();
                        if !(200..300).contains(&status) {
                            (
                                SanitizedOutcome {
                                    client: "rune",
                                    mode,
                                    outcome: "http_error",
                                    http_status: Some(status),
                                    readable: true,
                                    reason: Some("non_2xx_status".to_string()),
                                    body_preview: Some(text.chars().take(120).collect()),
                                    set_cookie_present,
                                    location_present,
                                    payload_bytes,
                                    retrieval: None,
                                    mock_url: None,
                                    mock_filename: None,
                                },
                                None,
                                None,
                            )
                        } else {
                            match validate_catbox_url(&text, &expected_origin, &expected_prefix) {
                                Ok((valid_url, fname)) => (
                                    SanitizedOutcome {
                                        client: "rune",
                                        mode,
                                        outcome: "ok",
                                        http_status: Some(status),
                                        readable: true,
                                        reason: None,
                                        body_preview: None,
                                        set_cookie_present,
                                        location_present,
                                        payload_bytes,
                                        retrieval: None,
                                        mock_url: print_mock_url.then(|| valid_url.clone()),
                                        mock_filename: print_mock_url.then(|| fname.clone()),
                                    },
                                    Some(valid_url),
                                    Some(fname),
                                ),
                                Err(reason) => (
                                    SanitizedOutcome {
                                        client: "rune",
                                        mode,
                                        outcome: "http_200_invalid_body",
                                        http_status: Some(status),
                                        readable: true,
                                        reason: Some(reason.to_string()),
                                        body_preview: Some(text.chars().take(120).collect()),
                                        set_cookie_present,
                                        location_present,
                                        payload_bytes,
                                        retrieval: None,
                                        mock_url: None,
                                        mock_filename: None,
                                    },
                                    None,
                                    None,
                                ),
                            }
                        }
                    }
                }
            };

            if verify_get && let Some(ref url) = raw_url {
                match verify_signed_out_get(url, &sha256, payload_bytes, user_agent.as_deref())
                    .await
                {
                    Ok(check) => out.retrieval = Some(check),
                    Err(err) => {
                        out.reason = Some(format!("retrieval_error:{err}"));
                    }
                }
            }

            if let Some(path) = private_out {
                if let Some(parent) = path.parent() {
                    let _ = fs::create_dir_all(parent);
                }
                let rec = PrivateRecord {
                    timestamp_unix: SystemTime::now()
                        .duration_since(UNIX_EPOCH)
                        .unwrap_or_default()
                        .as_secs(),
                    mode,
                    payload_bytes,
                    payload_sha256: sha256,
                    outcome: out.outcome,
                    http_status: out.http_status,
                    url: raw_url,
                    filename: raw_filename,
                    retrieval: out.retrieval.as_ref().map(|r| RetrievalCheck {
                        status: r.status,
                        content_type: r.content_type.clone(),
                        set_cookie_present: r.set_cookie_present,
                        location_present: r.location_present,
                        content_length: r.content_length,
                        size_matches: r.size_matches,
                        sha256_matches: r.sha256_matches,
                    }),
                };
                if let Ok(mut f) = fs::OpenOptions::new()
                    .create(true)
                    .write(true)
                    .truncate(true)
                    .mode(0o600)
                    .open(&path)
                {
                    use std::io::Write;
                    let _ = f.write_all(serde_json::to_string_pretty(&rec).unwrap().as_bytes());
                }
            }

            println!("{}", serde_json::to_string_pretty(&out).unwrap());
        }
        "delete" => {
            let Some(hash) = userhash else {
                eprintln!("CATBOX_USERHASH env var is required for deletefiles.");
                std::process::exit(2);
            };
            let files = arg_val(&args, "--files").unwrap_or_else(|| {
                eprintln!("Missing --files <space-separated-names>");
                std::process::exit(2);
            });
            let body = build_multipart_delete(&boundary, &hash, &files);
            let client = build_rune_client(20, user_agent.as_deref())
                .expect("build reqwest client");
            let resp = client
                .post(endpoint)
                .header(
                    header::CONTENT_TYPE,
                    format!("multipart/form-data; boundary={boundary}"),
                )
                .header(header::CONTENT_LENGTH, body.len())
                .body(body)
                .send()
                .await
                .unwrap_or_else(|e| {
                    eprintln!("Delete request failed: {e}");
                    std::process::exit(1);
                });
            let status = resp.status().as_u16();
            let text = resp.text().await.unwrap_or_default();
            println!(
                "{}",
                serde_json::to_string_pretty(&serde_json::json!({
                    "action": "deletefiles",
                    "httpStatus": status,
                    "bodyPreview": text.chars().take(120).collect::<String>(),
                }))
                .unwrap()
            );
        }
        "get-public" => {
            let client = build_rune_client(15, user_agent.as_deref())
                .expect("build reqwest client");
            match client.get(endpoint).send().await {
                Ok(r) => println!("status={} ct={:?}", r.status(), r.headers().get(header::CONTENT_TYPE)),
                Err(e) => println!("error={}", format_err_chain(&e)),
            }
        }
        _ => {
            eprintln!("Unknown subcommand: {subcmd}");
            std::process::exit(2);
        }
    }
}
