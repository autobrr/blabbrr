use reqwest::{Client, header};
use ring::digest::{Context, SHA256};
use serde::Serialize;
use serde_json::Value;
use std::{
    collections::BTreeMap,
    env, fs,
    path::PathBuf,
    time::{Duration, SystemTime, UNIX_EPOCH},
};
use tokio::sync::oneshot;
use url::Url;

const DISALLOWED_PATHS: &[&str] = &[
    "/",
    "/upload",
    "/upload.php",
    "/tos",
    "/report",
    "/donate",
    "/grill",
    "/favicon.ico",
    "/robots.txt",
];

fn sha256_hex(bytes: &[u8]) -> String {
    let mut ctx = Context::new(&SHA256);
    ctx.update(bytes);
    hex::encode(ctx.finish().as_ref())
}

/// Mirrors `native/core/src/transport.rs` uploader client configuration:
/// - `rustls-tls`
/// - `no_proxy()`
/// - `redirect::Policy::none()` (reject redirects)
/// - `connect_timeout(6s)`
/// - no cookie store (isolated from chat cookies and provider Set-Cookie)
fn build_rune_client() -> Result<Client, String> {
    Client::builder()
        .no_proxy()
        .redirect(reqwest::redirect::Policy::none())
        .connect_timeout(Duration::from_secs(6))
        .timeout(Duration::from_secs(30))
        .build()
        .map_err(|e| format!("failed to build reqwest client: {e}"))
}

fn build_multipart_body(
    boundary: &str,
    filename: &str,
    mime_type: &str,
    file_bytes: &[u8],
    expiry: Option<&str>,
) -> Vec<u8> {
    let safe_filename = filename.replace(['"', '\r', '\n'], "_");
    let mut body = Vec::with_capacity(file_bytes.len() + 256);
    body.extend_from_slice(format!("--{boundary}\r\n").as_bytes());
    body.extend_from_slice(
        format!(
            "Content-Disposition: form-data; name=\"files[]\"; filename=\"{safe_filename}\"\r\n"
        )
        .as_bytes(),
    );
    body.extend_from_slice(format!("Content-Type: {mime_type}\r\n\r\n").as_bytes());
    body.extend_from_slice(file_bytes);
    body.extend_from_slice(b"\r\n");

    if let Some(exp) = expiry {
        body.extend_from_slice(format!("--{boundary}\r\n").as_bytes());
        body.extend_from_slice(b"Content-Disposition: form-data; name=\"expiry\"\r\n\r\n");
        body.extend_from_slice(exp.as_bytes());
        body.extend_from_slice(b"\r\n");
    }

    body.extend_from_slice(format!("--{boundary}--\r\n").as_bytes());
    body
}

fn validate_public_link(
    raw_url: &str,
    allow_http_mock: bool,
    expected_host: &str,
) -> Result<String, String> {
    if raw_url.is_empty() {
        return Err("missing URL".into());
    }
    if raw_url.bytes().any(|b| b <= 0x20 || b == 0x7f) {
        return Err("URL contains control characters or whitespace".into());
    }
    let parsed = Url::parse(raw_url).map_err(|_| "malformed URL".to_string())?;
    let scheme_ok = if allow_http_mock {
        matches!(parsed.scheme(), "http" | "https")
    } else {
        parsed.scheme() == "https"
    };
    if !scheme_ok {
        return Err(format!("unexpected scheme {}", parsed.scheme()));
    }
    if !parsed.username().is_empty() || parsed.password().is_some() {
        return Err("URL contains embedded credentials".into());
    }
    let host_port = match (parsed.host_str(), parsed.port()) {
        (Some(h), Some(p)) => format!("{h}:{p}"),
        (Some(h), None) => h.to_string(),
        _ => return Err("missing host".into()),
    };
    if !host_port.eq_ignore_ascii_case(expected_host) {
        return Err(format!(
            "unexpected host {host_port} (expected {expected_host})"
        ));
    }
    if parsed.query().is_some() || parsed.fragment().is_some() {
        return Err("URL contains unexpected query or fragment".into());
    }
    let path = parsed.path();
    let lower = path.to_ascii_lowercase();
    if DISALLOWED_PATHS.contains(&lower.as_str())
        || lower.starts_with("/static/")
        || path.contains("..")
        || path.len() < 2
    {
        return Err(format!("disallowed path {path}"));
    }
    Ok(parsed.to_string())
}

fn sanitize_url(raw_url: &str) -> String {
    match Url::parse(raw_url) {
        Ok(u) => {
            let ext = u
                .path()
                .rsplit_once('.')
                .map(|(_, e)| format!(".{e}"))
                .unwrap_or_default();
            format!("{}/<redacted>{ext}", u.origin().ascii_serialization())
        }
        Err(_) => "<invalid-url>".into(),
    }
}

#[derive(Debug, Serialize)]
struct UploadOutcome {
    ok: bool,
    kind: String,
    status: Option<u16>,
    reason: Option<String>,
    headers: BTreeMap<String, String>,
    url: Option<String>,
    top_keys: Option<Vec<String>>,
    file_keys: Option<Vec<String>>,
    expiry_field: Option<Value>,
    body_preview: Option<String>,
}

struct UploadRequest<'a> {
    endpoint: &'a str,
    filename: &'a str,
    mime_type: &'a str,
    file_bytes: &'a [u8],
    expiry: Option<&'a str>,
    allow_http_mock: bool,
    expected_host: &'a str,
}

async fn upload_once(
    client: &Client,
    req_spec: UploadRequest<'_>,
    cancel_rx: Option<oneshot::Receiver<()>>,
) -> UploadOutcome {
    let nonce = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
        .as_nanos();
    let boundary = format!("blabbrrQuaxBoundary{nonce:x}");
    let body = build_multipart_body(
        &boundary,
        req_spec.filename,
        req_spec.mime_type,
        req_spec.file_bytes,
        req_spec.expiry,
    );
    let content_type = format!("multipart/form-data; boundary={boundary}");

    let req = client
        .post(req_spec.endpoint)
        .header(header::CONTENT_TYPE, content_type)
        .header(header::CONTENT_LENGTH, body.len())
        .body(body);

    let send_fut = async move {
        let response = req.send().await?;
        let status = response.status().as_u16();
        let mut headers = BTreeMap::new();
        for (name, value) in response.headers() {
            if let Ok(v) = value.to_str() {
                headers.insert(name.as_str().to_ascii_lowercase(), v.to_string());
            }
        }
        let text = response.text().await?;
        Ok::<(u16, BTreeMap<String, String>, String), reqwest::Error>((status, headers, text))
    };

    let wire = match cancel_rx {
        Some(stopped) => {
            tokio::select! {
                biased;
                _ = stopped => {
                    return UploadOutcome {
                        ok: false,
                        kind: "aborted".into(),
                        status: None,
                        reason: Some("transfer cancelled".into()),
                        headers: BTreeMap::new(),
                        url: None,
                        top_keys: None,
                        file_keys: None,
                        expiry_field: None,
                        body_preview: None,
                    };
                }
                result = send_fut => result,
            }
        }
        None => send_fut.await,
    };

    let (status, headers, text) = match wire {
        Ok(tuple) => tuple,
        Err(err) => {
            return UploadOutcome {
                ok: false,
                kind: if err.is_timeout() {
                    "timeout".into()
                } else {
                    "network_error".into()
                },
                status: None,
                reason: Some(err.to_string()),
                headers: BTreeMap::new(),
                url: None,
                top_keys: None,
                file_keys: None,
                expiry_field: None,
                body_preview: None,
            };
        }
    };

    if (300..400).contains(&status) {
        return UploadOutcome {
            ok: false,
            kind: "redirect_rejected".into(),
            status: Some(status),
            reason: Some(format!("redirect HTTP {status} rejected")),
            headers,
            url: None,
            top_keys: None,
            file_keys: None,
            expiry_field: None,
            body_preview: None,
        };
    }

    if status != 200 {
        return UploadOutcome {
            ok: false,
            kind: "http_error".into(),
            status: Some(status),
            reason: Some(format!("HTTP {status}")),
            headers,
            url: None,
            top_keys: None,
            file_keys: None,
            expiry_field: None,
            body_preview: Some(text.chars().take(200).collect()),
        };
    }

    let parsed: Value = match serde_json::from_str(&text) {
        Ok(v) => v,
        Err(_) => {
            return UploadOutcome {
                ok: false,
                kind: "unreadable_response".into(),
                status: Some(status),
                reason: Some("invalid JSON".into()),
                headers,
                url: None,
                top_keys: None,
                file_keys: None,
                expiry_field: None,
                body_preview: Some(text.chars().take(200).collect()),
            };
        }
    };

    let Some(obj) = parsed.as_object() else {
        return UploadOutcome {
            ok: false,
            kind: "unreadable_response".into(),
            status: Some(status),
            reason: Some("JSON root is not an object".into()),
            headers,
            url: None,
            top_keys: None,
            file_keys: None,
            expiry_field: None,
            body_preview: None,
        };
    };

    let mut top_keys: Vec<String> = obj.keys().cloned().collect();
    top_keys.sort();

    if obj.get("success").and_then(Value::as_bool) != Some(true) {
        let reason = obj
            .get("message")
            .or_else(|| obj.get("description"))
            .and_then(Value::as_str)
            .unwrap_or("success=false")
            .to_string();
        return UploadOutcome {
            ok: false,
            kind: "provider_rejected".into(),
            status: Some(status),
            reason: Some(reason),
            headers,
            url: None,
            top_keys: Some(top_keys),
            file_keys: None,
            expiry_field: None,
            body_preview: None,
        };
    }

    let Some(entry) = obj
        .get("files")
        .and_then(Value::as_array)
        .and_then(|arr| arr.first())
        .and_then(Value::as_object)
    else {
        return UploadOutcome {
            ok: false,
            kind: "unreadable_response".into(),
            status: Some(status),
            reason: Some("missing files[0] object".into()),
            headers,
            url: None,
            top_keys: Some(top_keys),
            file_keys: None,
            expiry_field: None,
            body_preview: None,
        };
    };

    let mut file_keys: Vec<String> = entry.keys().cloned().collect();
    file_keys.sort();
    let expiry_field = entry.get("expiry").or_else(|| obj.get("expiry")).cloned();

    let raw_url = entry.get("url").and_then(Value::as_str).unwrap_or("");
    match validate_public_link(raw_url, req_spec.allow_http_mock, req_spec.expected_host) {
        Ok(valid_url) => UploadOutcome {
            ok: true,
            kind: "ok".into(),
            status: Some(status),
            reason: None,
            headers,
            url: Some(valid_url),
            top_keys: Some(top_keys),
            file_keys: Some(file_keys),
            expiry_field,
            body_preview: None,
        },
        Err(reason) => UploadOutcome {
            ok: false,
            kind: "invalid_link".into(),
            status: Some(status),
            reason: Some(reason),
            headers,
            url: None,
            top_keys: Some(top_keys),
            file_keys: Some(file_keys),
            expiry_field,
            body_preview: None,
        },
    }
}

#[derive(Debug, Serialize)]
struct SignedOutCheck {
    status: u16,
    redirected: bool,
    headers: BTreeMap<String, String>,
    byte_length: usize,
    exact_match: bool,
    sha256: String,
}

async fn verify_signed_out(url: &str, expected: &[u8]) -> Result<SignedOutCheck, String> {
    let client = build_rune_client()?;
    let resp = client
        .get(url)
        .send()
        .await
        .map_err(|e| format!("signed-out GET failed: {e}"))?;
    let status = resp.status().as_u16();
    let mut headers = BTreeMap::new();
    for (name, value) in resp.headers() {
        if let Ok(v) = value.to_str() {
            headers.insert(name.as_str().to_ascii_lowercase(), v.to_string());
        }
    }
    let bytes = resp
        .bytes()
        .await
        .map_err(|e| format!("signed-out body read failed: {e}"))?;
    let sha = sha256_hex(&bytes);
    let expected_sha = sha256_hex(expected);
    Ok(SignedOutCheck {
        status,
        redirected: (300..400).contains(&status),
        headers,
        byte_length: bytes.len(),
        exact_match: bytes.as_ref() == expected && sha == expected_sha,
        sha256: sha,
    })
}

async fn mock_inspect(client: &Client, base_url: &str) -> Result<Value, String> {
    client
        .get(format!("{base_url}/__inspect"))
        .send()
        .await
        .map_err(|e| e.to_string())?
        .json::<Value>()
        .await
        .map_err(|e| e.to_string())
}

async fn mock_reset(client: &Client, base_url: &str) -> Result<(), String> {
    client
        .post(format!("{base_url}/__reset"))
        .send()
        .await
        .map_err(|e| e.to_string())?;
    Ok(())
}

async fn run_mock_suite(base_url: &str, sample_bytes: &[u8]) -> Result<Value, String> {
    let parsed_base = Url::parse(base_url).map_err(|e| e.to_string())?;
    let expected_host = match (parsed_base.host_str(), parsed_base.port()) {
        (Some(h), Some(p)) => format!("{h}:{p}"),
        (Some(h), None) => h.to_string(),
        _ => return Err("invalid base URL".into()),
    };
    let client = build_rune_client()?;
    let mut results = Vec::new();

    // 1. Happy path (even without CORS headers — Rune is native HTTP, not bound by browser CORS)
    for (case_name, path) in [
        ("success_with_cors", "/upload"),
        ("success_without_cors", "/upload-no-cors"),
    ] {
        mock_reset(&client, base_url).await?;
        let endpoint = format!("{base_url}{path}");
        let out = upload_once(
            &client,
            UploadRequest {
                endpoint: &endpoint,
                filename: "sample.png",
                mime_type: "image/png",
                file_bytes: sample_bytes,
                expiry: Some("1"),
                allow_http_mock: true,
                expected_host: &expected_host,
            },
            None,
        )
        .await;
        if !out.ok {
            return Err(format!("{case_name} failed: {out:?}"));
        }
        let inspected = mock_inspect(&client, base_url).await?;
        let reqs = inspected["requests"]
            .as_array()
            .ok_or("missing requests array")?;
        if reqs.len() != 1 {
            return Err(format!(
                "{case_name}: expected 1 request, got {}",
                reqs.len()
            ));
        }
        let hdrs = &reqs[0]["headers"];
        if !hdrs["cookie"].is_null()
            || !hdrs["referer"].is_null()
            || !hdrs["xRequestedWith"].is_null()
        {
            return Err(format!("{case_name}: leaked unexpected headers: {hdrs}"));
        }
        if reqs[0]["fields"]["expiry"].as_str() != Some("1") {
            return Err(format!("{case_name}: expiry field mismatch"));
        }
        let public_url = out.url.as_deref().ok_or("missing url")?;
        let dl = verify_signed_out(public_url, sample_bytes).await?;
        if dl.status != 200 || !dl.exact_match || dl.redirected {
            return Err(format!("{case_name}: signed-out check failed: {dl:?}"));
        }
        results.push(serde_json::json!({
            "test": case_name,
            "pass": true,
            "signedOutMatch": dl.exact_match,
        }));
    }

    // 2. Provider Set-Cookie is not stored or echoed on subsequent uploads
    {
        mock_reset(&client, base_url).await?;
        let first_url = format!("{base_url}/upload-set-cookie");
        let first = upload_once(
            &client,
            UploadRequest {
                endpoint: &first_url,
                filename: "sample.png",
                mime_type: "image/png",
                file_bytes: sample_bytes,
                expiry: Some("1"),
                allow_http_mock: true,
                expected_host: &expected_host,
            },
            None,
        )
        .await;
        if !first.ok {
            return Err(format!("set_cookie first upload failed: {first:?}"));
        }
        let second_url = format!("{base_url}/upload");
        let second = upload_once(
            &client,
            UploadRequest {
                endpoint: &second_url,
                filename: "sample.png",
                mime_type: "image/png",
                file_bytes: sample_bytes,
                expiry: Some("1"),
                allow_http_mock: true,
                expected_host: &expected_host,
            },
            None,
        )
        .await;
        if !second.ok {
            return Err(format!("set_cookie second upload failed: {second:?}"));
        }
        let inspected = mock_inspect(&client, base_url).await?;
        let reqs = inspected["requests"].as_array().ok_or("missing requests")?;
        if reqs.len() != 2 || !reqs[1]["headers"]["cookie"].is_null() {
            return Err(format!(
                "provider cookie leaked on second request: {reqs:?}"
            ));
        }
        results.push(serde_json::json!({ "test": "provider_cookie_isolated", "pass": true }));
    }

    // 3. Redirect rejected without following
    {
        mock_reset(&client, base_url).await?;
        let redirect_url = format!("{base_url}/upload-redirect");
        let out = upload_once(
            &client,
            UploadRequest {
                endpoint: &redirect_url,
                filename: "sample.png",
                mime_type: "image/png",
                file_bytes: sample_bytes,
                expiry: Some("1"),
                allow_http_mock: true,
                expected_host: &expected_host,
            },
            None,
        )
        .await;
        let inspected = mock_inspect(&client, base_url).await?;
        let reqs = inspected["requests"].as_array().ok_or("missing requests")?;
        if out.ok || out.kind != "redirect_rejected" || reqs.len() != 1 {
            return Err(format!(
                "redirect_rejected failed: out={out:?}, reqs={reqs:?}"
            ));
        }
        results.push(serde_json::json!({ "test": "redirect_rejected", "pass": true }));
    }

    // 4. HTTP error codes (no silent retries)
    for (name, path, code) in [
        ("empty_file_400", "/upload-400-empty", 400u16),
        ("oversize_413", "/upload-413-limit", 413u16),
        ("disallowed_type_415", "/upload-415-type", 415u16),
        ("rate_limit_429", "/upload-429-ratelimit", 429u16),
        ("upstream_502", "/upload-502-error", 502u16),
    ] {
        mock_reset(&client, base_url).await?;
        let payload = if code == 400 { &[][..] } else { sample_bytes };
        let endpoint = format!("{base_url}{path}");
        let out = upload_once(
            &client,
            UploadRequest {
                endpoint: &endpoint,
                filename: "sample.png",
                mime_type: "image/png",
                file_bytes: payload,
                expiry: Some("1"),
                allow_http_mock: true,
                expected_host: &expected_host,
            },
            None,
        )
        .await;
        let inspected = mock_inspect(&client, base_url).await?;
        let reqs = inspected["requests"].as_array().ok_or("missing requests")?;
        if out.ok || out.kind != "http_error" || out.status != Some(code) || reqs.len() != 1 {
            return Err(format!("{name} failed: out={out:?}, reqs={reqs:?}"));
        }
        results.push(serde_json::json!({ "test": name, "pass": true, "status": code }));
    }

    // 5. Unreadable / malformed / rejected / invalid link responses
    for (name, path, expected_kind) in [
        (
            "malformed_json",
            "/upload-malformed-json",
            "unreadable_response",
        ),
        (
            "success_false",
            "/upload-success-false",
            "provider_rejected",
        ),
        ("bad_url_host", "/upload-bad-url-host", "invalid_link"),
        ("bad_url_creds", "/upload-bad-url-creds", "invalid_link"),
        ("bad_url_mgmt", "/upload-bad-url-mgmt", "invalid_link"),
    ] {
        mock_reset(&client, base_url).await?;
        let endpoint = format!("{base_url}{path}");
        let out = upload_once(
            &client,
            UploadRequest {
                endpoint: &endpoint,
                filename: "sample.png",
                mime_type: "image/png",
                file_bytes: sample_bytes,
                expiry: Some("1"),
                allow_http_mock: true,
                expected_host: &expected_host,
            },
            None,
        )
        .await;
        if out.ok || out.kind != expected_kind {
            return Err(format!(
                "{name} failed: expected {expected_kind}, got {out:?}"
            ));
        }
        results.push(serde_json::json!({ "test": name, "pass": true, "kind": out.kind }));
    }

    // 6. Interrupted transfer mid-response
    {
        mock_reset(&client, base_url).await?;
        let drop_url = format!("{base_url}/upload-drop-mid-body");
        let out = upload_once(
            &client,
            UploadRequest {
                endpoint: &drop_url,
                filename: "sample.png",
                mime_type: "image/png",
                file_bytes: sample_bytes,
                expiry: Some("1"),
                allow_http_mock: true,
                expected_host: &expected_host,
            },
            None,
        )
        .await;
        let inspected = mock_inspect(&client, base_url).await?;
        let reqs = inspected["requests"].as_array().ok_or("missing requests")?;
        if out.ok || out.kind != "network_error" || reqs.len() != 1 {
            return Err(format!("interrupted_mid_response failed: {out:?}"));
        }
        results.push(serde_json::json!({ "test": "interrupted_mid_response", "pass": true }));
    }

    // 7. Client-side cancellation via oneshot channel (mirrors blabbrr-core transport.rs)
    {
        mock_reset(&client, base_url).await?;
        let (tx, rx) = oneshot::channel::<()>();
        tokio::spawn(async move {
            tokio::time::sleep(Duration::from_millis(120)).await;
            let _ = tx.send(());
        });
        let slow_url = format!("{base_url}/upload-slow");
        let out = upload_once(
            &client,
            UploadRequest {
                endpoint: &slow_url,
                filename: "sample.png",
                mime_type: "image/png",
                file_bytes: sample_bytes,
                expiry: Some("1"),
                allow_http_mock: true,
                expected_host: &expected_host,
            },
            Some(rx),
        )
        .await;
        if out.ok || out.kind != "aborted" {
            return Err(format!("client_abort failed: {out:?}"));
        }
        results.push(serde_json::json!({ "test": "client_abort", "pass": true }));
    }

    Ok(serde_json::json!({
        "client": "rune-reqwest",
        "mode": "mock",
        "passed": results.len(),
        "results": results,
    }))
}

async fn run_live_probe(
    endpoint: &str,
    filename: &str,
    mime_type: &str,
    payload: &[u8],
    expiry: Option<&str>,
) -> Result<Value, String> {
    let client = build_rune_client()?;
    let out = upload_once(
        &client,
        UploadRequest {
            endpoint,
            filename,
            mime_type,
            file_bytes: payload,
            expiry,
            allow_http_mock: false,
            expected_host: "qu.ax",
        },
        None,
    )
    .await;

    let (signed_out, signed_out_error) = if let Some(ref url) = out.url {
        match verify_signed_out(url, payload).await {
            Ok(check) => (Some(check), None),
            Err(err) => (None, Some(err)),
        }
    } else {
        (None, None)
    };

    let home = env::var("HOME").unwrap_or_else(|_| "/tmp".into());
    let scratch_dir = PathBuf::from(home).join(".cache/agent-scratch/blabbrr-providers/quax");
    fs::create_dir_all(&scratch_dir).map_err(|e| e.to_string())?;
    let stamp = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
        .as_secs();
    let private_path = scratch_dir.join(format!("live-rune-{stamp}-{filename}.json"));
    let private_record = serde_json::json!({
        "timestamp_unix": stamp,
        "client": "rune-reqwest",
        "endpoint": endpoint,
        "filename": filename,
        "mime_type": mime_type,
        "expiry": expiry,
        "payload_size": payload.len(),
        "payload_sha256": sha256_hex(payload),
        "outcome": out,
        "signed_out": signed_out,
        "signed_out_error": signed_out_error,
    });
    fs::write(
        &private_path,
        serde_json::to_string_pretty(&private_record).map_err(|e| e.to_string())?,
    )
    .map_err(|e| e.to_string())?;
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        fs::set_permissions(&private_path, fs::Permissions::from_mode(0o600))
            .map_err(|e| e.to_string())?;
    }

    let sanitized_headers: BTreeMap<String, String> = out
        .headers
        .iter()
        .map(|(k, v)| {
            let val = if k == "location" {
                sanitize_url(v)
            } else {
                v.clone()
            };
            (k.clone(), val)
        })
        .collect();

    Ok(serde_json::json!({
        "client": "rune-reqwest",
        "mode": "live",
        "endpoint": endpoint,
        "filename": filename,
        "expiry": expiry,
        "payload_size": payload.len(),
        "ok": out.ok,
        "kind": out.kind,
        "status": out.status,
        "reason": out.reason,
        "headers": sanitized_headers,
        "cors_header": out.headers.get("access-control-allow-origin"),
        "set_cookie": out.headers.get("set-cookie"),
        "content_type": out.headers.get("content-type"),
        "body_preview": if out.ok { None } else { out.body_preview },
        "sanitized_url": out.url.as_deref().map(sanitize_url),
        "top_keys": out.top_keys,
        "file_keys": out.file_keys,
        "expiry_field": out.expiry_field,
        "signed_out": signed_out,
        "signed_out_error": signed_out_error.map(|e| e.replace(out.url.as_deref().unwrap_or(""), "<redacted>")),
        "private_record_path": private_path.to_string_lossy(),
    }))
}

fn flag_value(args: &[String], name: &str) -> Option<String> {
    args.iter()
        .position(|a| a == name)
        .and_then(|i| args.get(i + 1))
        .cloned()
}

#[tokio::main(flavor = "current_thread")]
async fn main() {
    let args: Vec<String> = env::args().collect();
    let mode = flag_value(&args, "--mode").unwrap_or_else(|| "mock".into());

    let result = match mode.as_str() {
        "mock" => {
            let base_url =
                flag_value(&args, "--base-url").expect("--base-url is required in --mode mock");
            let sample_path =
                flag_value(&args, "--file-path").expect("--file-path is required in --mode mock");
            let bytes = fs::read(&sample_path).expect("failed to read sample file");
            run_mock_suite(&base_url, &bytes).await
        }
        "live" => {
            if !args.iter().any(|a| a == "--confirm-live-upload") {
                eprintln!("Refusing live upload without --confirm-live-upload");
                std::process::exit(2);
            }
            let endpoint =
                flag_value(&args, "--endpoint").unwrap_or_else(|| "https://qu.ax/upload".into());
            let filename = flag_value(&args, "--filename").unwrap_or_else(|| "probe.png".into());
            let mime = flag_value(&args, "--mime").unwrap_or_else(|| "image/png".into());
            let expiry = flag_value(&args, "--expiry");
            let file_path =
                flag_value(&args, "--file-path").expect("--file-path is required in --mode live");
            let bytes = fs::read(&file_path).expect("failed to read payload file");
            run_live_probe(&endpoint, &filename, &mime, &bytes, expiry.as_deref()).await
        }
        other => Err(format!("unknown mode: {other}")),
    };

    match result {
        Ok(value) => {
            println!("{}", serde_json::to_string_pretty(&value).unwrap());
        }
        Err(err) => {
            eprintln!("error: {err}");
            std::process::exit(1);
        }
    }
}
