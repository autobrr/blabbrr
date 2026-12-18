use ring::{
    digest,
    rand::{SecureRandom, SystemRandom},
};
use std::{
    io::{self, Read, Write},
    net::{Ipv4Addr, TcpListener, TcpStream},
    sync::mpsc::{self, RecvTimeoutError},
    thread,
    time::{Duration, Instant},
};
use url::Url;

pub(crate) const TIMEOUT: Duration = Duration::from_secs(300);

#[derive(Debug, PartialEq)]
pub(crate) enum Return {
    Code(String),
    Failed,
}

pub(crate) struct Attempt {
    pub(crate) url: String,
    pub(crate) verifier: String,
    _cancel: mpsc::Sender<()>,
}

fn random() -> Option<String> {
    let mut bytes = [0; 32];
    SystemRandom::new().fill(&mut bytes).ok()?;
    Some(hex::encode(bytes))
}

pub(crate) fn challenge(verifier: &str) -> String {
    hex::encode(digest::digest(&digest::SHA256, verifier.as_bytes()).as_ref())
}

pub(crate) fn start(
    start: &str,
    timeout: Duration,
    done: impl FnOnce(Option<Return>) + Send + 'static,
) -> Option<Attempt> {
    let mut url = Url::parse(start).ok()?;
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
    url.query_pairs_mut()
        .append_pair("port", &port.to_string())
        .append_pair("state", &state)
        .append_pair("challenge", &challenge(&verifier));
    let (cancel, stop) = mpsc::channel();
    thread::Builder::new()
        .name("blabbrr-oidc".into())
        .spawn(move || done(listen(listener, &state, stop, timeout)))
        .ok()?;
    Some(Attempt {
        url: url.into(),
        verifier,
        _cancel: cancel,
    })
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

#[cfg(test)]
pub(crate) mod tests {
    use super::*;
    use std::net::SocketAddr;

    pub(crate) fn visit(port: u16, request: &str) -> String {
        let mut stream = TcpStream::connect(SocketAddr::from((Ipv4Addr::LOCALHOST, port))).unwrap();
        stream.write_all(request.as_bytes()).unwrap();
        let mut answer = String::new();
        let _ = stream.read_to_string(&mut answer);
        answer
    }

    pub(crate) fn port_and_state(address: &str) -> (u16, String) {
        let url = Url::parse(address).unwrap();
        let find = |name: &str| {
            url.query_pairs()
                .find(|(key, _)| key == name)
                .map(|(_, value)| value.into_owned())
                .unwrap()
        };
        (find("port").parse().unwrap(), find("state"))
    }

    pub(crate) fn redirect(port: u16, query: &str) -> String {
        format!("GET /blabbrr?{query} HTTP/1.1\r\nHost: 127.0.0.1:{port}\r\n\r\n")
    }

    fn begin(timeout: Duration) -> (Attempt, mpsc::Receiver<Option<Return>>) {
        let (tx, rx) = mpsc::channel();
        let attempt = start(
            "http://127.0.0.1:9/chat/api/auth/oidc/rune",
            timeout,
            move |r| {
                let _ = tx.send(r);
            },
        )
        .unwrap();
        (attempt, rx)
    }

    #[test]
    fn builds_the_provider_address_with_a_pkce_challenge() {
        let (attempt, _) = begin(TIMEOUT);
        let url = Url::parse(&attempt.url).unwrap();
        assert_eq!(url.path(), "/chat/api/auth/oidc/rune");
        let pairs: Vec<(String, String)> = url.query_pairs().into_owned().collect();
        let names: Vec<&str> = pairs.iter().map(|(key, _)| key.as_str()).collect();
        assert_eq!(names, ["port", "state", "challenge"]);
        assert!(pairs[0].1.parse::<u16>().unwrap() >= 1024);
        assert_eq!(hex::decode(&pairs[1].1).unwrap().len(), 32);
        assert_eq!(pairs[2].1, challenge(&attempt.verifier));
        assert_eq!(hex::decode(&attempt.verifier).unwrap().len(), 32);
        assert_eq!(hex::decode(&pairs[2].1).unwrap().len(), 32);
    }

    #[test]
    fn refuses_a_server_over_plain_http_elsewhere() {
        let started = start(
            "http://chat.example.test/api/auth/oidc/rune",
            TIMEOUT,
            |_| {},
        );
        assert!(started.is_none());
        assert!(
            start(
                "https://chat.example.test/api/auth/oidc/rune",
                TIMEOUT,
                |_| {}
            )
            .is_some()
        );
    }

    #[test]
    fn returns_the_code_for_this_state_and_ignores_other_requests() {
        let (attempt, done) = begin(TIMEOUT);
        let (port, state) = port_and_state(&attempt.url);

        let stranger = visit(port, &redirect(port, "state=00&code=stolen"));
        assert!(
            stranger.is_empty(),
            "a request for another state gets no answer"
        );
        let wrong_host =
            format!("GET /blabbrr?state={state}&code=x HTTP/1.1\r\nHost: localhost:{port}\r\n\r\n");
        assert!(visit(port, &wrong_host).is_empty());
        let extra = visit(
            port,
            &redirect(port, &format!("state={state}&code=x&more=1")),
        );
        assert!(extra.is_empty());
        assert!(
            done.try_recv().is_err(),
            "still waiting for the right request"
        );

        let answer = visit(
            port,
            &redirect(port, &format!("state={state}&code=abc%2B1")),
        );
        assert!(answer.starts_with("HTTP/1.1 200 OK"));
        assert!(answer.ends_with("You can close this tab and return to blabbrr."));
        let code = done.recv_timeout(Duration::from_secs(5)).unwrap();
        assert_eq!(code, Some(Return::Code("abc+1".into())));
    }

    #[test]
    fn reports_a_provider_failure() {
        let (attempt, done) = begin(TIMEOUT);
        let (port, state) = port_and_state(&attempt.url);
        visit(
            port,
            &redirect(port, &format!("state={state}&error=failed")),
        );
        let result = done.recv_timeout(Duration::from_secs(5)).unwrap();
        assert_eq!(result, Some(Return::Failed));
    }

    #[test]
    fn dropping_the_attempt_closes_the_port() {
        let (attempt, done) = begin(TIMEOUT);
        let (port, _) = port_and_state(&attempt.url);
        drop(attempt);
        assert_eq!(done.recv_timeout(Duration::from_secs(5)).unwrap(), None);
        assert!(TcpStream::connect(SocketAddr::from((Ipv4Addr::LOCALHOST, port))).is_err());
    }

    #[test]
    fn gives_up_after_the_timeout() {
        let (_attempt, done) = begin(Duration::from_millis(100));
        assert_eq!(done.recv_timeout(Duration::from_secs(5)).unwrap(), None);
    }
}
