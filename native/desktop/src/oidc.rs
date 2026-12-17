use super::*;
use ring::{
    digest,
    rand::{SecureRandom, SystemRandom},
};
use std::{
    io::{self, Read, Write},
    net::{Ipv4Addr, TcpListener, TcpStream},
    sync::mpsc::{self, RecvTimeoutError},
    time::{Duration, Instant},
};
use url::Url;

pub(super) struct Attempt {
    state: String,
    _cancel: mpsc::Sender<()>,
}

fn random() -> Option<String> {
    let mut bytes = [0; 32];
    SystemRandom::new().fill(&mut bytes).ok()?;
    Some(hex::encode(bytes))
}

impl Window {
    pub(super) fn start_provider(&mut self, tx: &mut Tx) {
        self.form.error.clear();
        if self.open_browser(tx, Duration::from_secs(300)).is_none() {
            self.provider_failed();
        }
    }

    fn provider_failed(&mut self) {
        self.sign_in = SignIn::Idle;
        if let Some(provider) = self.chat.gate_panel(false).and_then(|panel| panel.oidc) {
            self.form.error = provider.failed;
        }
    }

    pub(super) fn open_browser(&mut self, tx: &mut Tx, timeout: Duration) -> Option<()> {
        let mut url = Url::parse(&self.chat.message_link("api/auth/oidc/rune")?).ok()?;
        if url.scheme() != "https"
            && !matches!(url.host_str(), Some("127.0.0.1" | "localhost" | "[::1]"))
        {
            return None;
        }
        let listener = TcpListener::bind((Ipv4Addr::LOCALHOST, 0)).ok()?;
        listener.set_nonblocking(true).ok()?;
        let port = listener.local_addr().ok()?.port();
        let state = random()?;
        let verifier = random()?;
        let challenge = hex::encode(digest::digest(&digest::SHA256, verifier.as_bytes()).as_ref());
        url.query_pairs_mut()
            .append_pair("port", &port.to_string())
            .append_pair("state", &state)
            .append_pair("challenge", &challenge);
        let handle = self.handle.clone()?;
        let (cancel, stop) = mpsc::channel();
        self.sign_in = SignIn::Browser(Attempt {
            state: state.clone(),
            _cancel: cancel,
        });
        let launched = state.clone();
        tx.open_url_redacted_then(url.as_str(), move |s: &mut Window, result, _| {
            if result.is_err() && s.waiting_for(&launched) {
                s.provider_failed();
            }
        })
        .ok()?;
        std::thread::spawn(move || {
            let code = listen(listener, &state, stop, timeout);
            let returned = code.is_some();
            handle.update(move |s, _| {
                if !s.waiting_for(&state) {
                    return;
                }
                if let Some(Return::Code(code)) = code
                    && s.chat
                        .redeem_provider(code, verifier, s.session_store(s.form.on("remember")))
                        .is_some()
                {
                    s.sign_in = SignIn::Submitting;
                } else {
                    s.provider_failed()
                }
                if returned && let Some(handle) = &s.handle {
                    handle.focus();
                }
            })
        });
        Some(())
    }

    fn waiting_for(&self, state: &str) -> bool {
        matches!(&self.sign_in, SignIn::Browser(attempt) if attempt.state == state)
    }
}

enum Return {
    Code(String),
    Failed,
}

fn listen(
    listener: TcpListener,
    state: &str,
    stop: mpsc::Receiver<()>,
    timeout: Duration,
) -> Option<Return> {
    let until = Instant::now() + timeout;
    let host = listener.local_addr().ok()?.to_string();
    while Instant::now() < until
        && matches!(
            stop.recv_timeout(Duration::from_millis(25)),
            Err(RecvTimeoutError::Timeout)
        )
    {
        match listener.accept() {
            Ok((mut stream, _)) => {
                if let Some(result) = read_return(&mut stream, &host, state) {
                    if Instant::now() >= until {
                        return None;
                    }
                    let _ = stream.set_write_timeout(Some(Duration::from_millis(250)));
                    let _ = stream.write_all(
                        concat!(
                            "HTTP/1.1 200 OK\r\n",
                            "Content-Type: text/plain; charset=utf-8\r\n",
                            "Cache-Control: no-store\r\nReferrer-Policy: no-referrer\r\n",
                            "Connection: close\r\n\r\n",
                            "You can close this tab and return to blabbrr."
                        )
                        .as_bytes(),
                    );
                    return Some(result);
                }
            }
            Err(e)
                if matches!(
                    e.kind(),
                    io::ErrorKind::WouldBlock | io::ErrorKind::Interrupted
                ) =>
            {
                continue;
            }
            Err(_) => break,
        }
    }
    None
}

fn read_return(stream: &mut TcpStream, host: &str, state: &str) -> Option<Return> {
    stream.set_nonblocking(false).ok()?;
    let mut buf = [0; 8192];
    let mut used = 0;
    let until = Instant::now() + Duration::from_millis(300);
    loop {
        stream
            .set_read_timeout(Some(until.checked_duration_since(Instant::now())?))
            .ok()?;
        let count = stream.read(&mut buf[used..]).ok()?;
        if count == 0 {
            return None;
        }
        used += count;
        let mut headers = [httparse::EMPTY_HEADER; 64];
        let mut req = httparse::Request::new(&mut headers);
        if req.parse(&buf[..used]).ok()?.is_partial() {
            continue;
        }
        if req.method != Some("GET")
            || !req
                .headers
                .iter()
                .any(|h| h.name.eq_ignore_ascii_case("host") && h.value == host.as_bytes())
        {
            return None;
        }
        let query = req.path?.strip_prefix("/blabbrr?")?;
        let pairs = url::form_urlencoded::parse(query.as_bytes()).collect::<Vec<_>>();
        if pairs.len() != 2 || !pairs.iter().any(|(k, v)| k == "state" && v == state) {
            return None;
        }
        return pairs
            .into_iter()
            .find_map(|(key, value)| match key.as_ref() {
                "code" if !value.is_empty() => Some(Return::Code(value.into_owned())),
                "error" => Some(Return::Failed),
                _ => None,
            });
    }
}
