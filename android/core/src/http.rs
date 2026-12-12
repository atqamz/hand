use std::time::Duration;

use iroh::endpoint::ReadError;
use tokio::time::{Instant, timeout, timeout_at};

use crate::alerts::{fleet_cookie, valid_cookie_value};
use crate::codes;
use crate::dialer::{Dialer, Notice, OpenError, StreamRecv, StreamSend};
use crate::open::valid_fleet;

pub const MAX_BODY: usize = 16 << 20;
pub const REQUEST_TIMEOUT: Duration = Duration::from_secs(30);
pub const UPLOAD_TIMEOUT: Duration = Duration::from_secs(120);
// The Board stops a skills read or sync after 5 minutes (skillsWait in internal/board); 10 s of slack.
pub const SKILLS_TIMEOUT: Duration = Duration::from_secs(310);
pub const MAX_UPLOAD: usize = 10 << 20;
pub const MAX_RANGE: usize = 1 << 20;
const MAX_HEAD: usize = 16 * 1024;
const MAX_LINE: usize = 64;

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Method {
    Get,
    Post,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum RequestError {
    Busy,
    NoHost,
    Unreachable,
    Unpaired,
    Lost,
    BoardNotRunning,
    TimedOut,
    TooLarge,
    Malformed,
}

impl RequestError {
    pub fn name(self) -> &'static str {
        match self {
            Self::Busy => "busy",
            Self::NoHost => "no_host",
            Self::Unreachable => "unreachable",
            Self::Unpaired => "unpaired",
            Self::Lost => "lost",
            Self::BoardNotRunning => "board_not_running",
            Self::TimedOut => "timed_out",
            Self::TooLarge => "too_large",
            Self::Malformed => "malformed",
        }
    }
}

impl From<OpenError> for RequestError {
    fn from(error: OpenError) -> Self {
        match error {
            OpenError::Busy => Self::Busy,
            OpenError::Lost => Self::Lost,
            OpenError::NotConfigured => Self::NoHost,
            OpenError::Unreachable => Self::Unreachable,
        }
    }
}

pub struct Request {
    bytes: Vec<u8>,
    timeout: Duration,
    max_body: usize,
    by_length: bool,
}

impl Request {
    pub fn new(
        method: Method,
        fleet: &str,
        path: &str,
        cookies: Option<&str>,
        csrf: Option<&str>,
        body: &[u8],
    ) -> Result<Self, RequestError> {
        Self::build(method, fleet, path, cookies, csrf, "application/json", body)
    }

    pub fn upload(
        fleet: &str,
        cookies: &str,
        csrf: &str,
        name: &str,
        bytes: &[u8],
    ) -> Result<Self, RequestError> {
        if bytes.len() > MAX_UPLOAD {
            return Err(RequestError::TooLarge);
        }
        let name = upload_name(name);
        let mut boundary = String::from("handboundary");
        let mut tries = 0u32;
        while contains(bytes, boundary.as_bytes()) {
            tries += 1;
            boundary = format!("handboundary{tries}");
        }
        let mut body = format!(
            "--{boundary}\r\nContent-Disposition: form-data; name=\"file\"; filename=\"{name}\"\r\nContent-Type: application/octet-stream\r\n\r\n"
        )
        .into_bytes();
        body.extend_from_slice(bytes);
        body.extend_from_slice(format!("\r\n--{boundary}--\r\n").as_bytes());
        Ok(Self::build(
            Method::Post,
            fleet,
            "/api/v1/inbox",
            Some(cookies),
            Some(csrf),
            &format!("multipart/form-data; boundary={boundary}"),
            &body,
        )?
        .within(UPLOAD_TIMEOUT))
    }

    fn build(
        method: Method,
        fleet: &str,
        path: &str,
        cookies: Option<&str>,
        csrf: Option<&str>,
        content_type: &str,
        body: &[u8],
    ) -> Result<Self, RequestError> {
        if method == Method::Get && !body.is_empty() {
            return Err(RequestError::Malformed);
        }
        let verb = match method {
            Method::Get => "GET",
            Method::Post => "POST",
        };
        let mut head = request_head(verb, fleet, path, cookies, csrf)?;
        if method == Method::Post {
            head.push_str(&format!(
                "Content-Type: {content_type}\r\nContent-Length: {}\r\n",
                body.len()
            ));
        }
        head.push_str("Connection: close\r\n\r\n");
        let mut bytes = head.into_bytes();
        bytes.extend_from_slice(body);
        Ok(Self {
            bytes,
            timeout: if matches!(
                (method, path.split('?').next()),
                (Method::Get, Some("/api/v1/skills")) | (Method::Post, Some("/api/v1/skills/sync"))
            ) {
                SKILLS_TIMEOUT
            } else {
                REQUEST_TIMEOUT
            },
            max_body: MAX_BODY,
            by_length: false,
        })
    }

    pub fn pair(fleet: &str, body: &[u8]) -> Result<Self, RequestError> {
        Self::new(Method::Post, fleet, "/api/v1/pair", None, None, body)
    }

    pub fn host(
        method: Method,
        fleet: &str,
        path: &str,
        cookies: &str,
    ) -> Result<Self, RequestError> {
        if method != Method::Get || path != "/api/v1/meta" {
            return Err(RequestError::Malformed);
        }
        let cookie = fleet_cookie(cookies, fleet).ok_or(RequestError::Unpaired)?;
        let bytes = format!(
            "GET {path} HTTP/1.1\r\nHost: localhost\r\nCookie: {cookie}\r\nConnection: close\r\n\r\n"
        )
        .into_bytes();
        Ok(Self {
            bytes,
            timeout: REQUEST_TIMEOUT,
            max_body: MAX_BODY,
            by_length: false,
        })
    }

    pub fn range(
        fleet: &str,
        path: &str,
        cookies: &str,
        from: u64,
        to: u64,
    ) -> Result<Self, RequestError> {
        if to < from || to - from >= MAX_RANGE as u64 {
            return Err(RequestError::Malformed);
        }
        let length = (to - from + 1) as usize;
        let mut head = request_head("GET", fleet, path, Some(cookies), None)?;
        head.push_str(&format!(
            "Range: bytes={from}-{to}\r\nConnection: close\r\n\r\n"
        ));
        Ok(Self {
            bytes: head.into_bytes(),
            timeout: REQUEST_TIMEOUT,
            max_body: length,
            by_length: false,
        })
    }

    pub fn within(mut self, timeout: Duration) -> Self {
        self.timeout = timeout;
        self
    }

    pub fn up_to(mut self, max_body: usize) -> Self {
        self.max_body = max_body;
        self
    }

    pub fn by_length(mut self) -> Self {
        self.by_length = true;
        self
    }
}

fn upload_name(name: &str) -> String {
    let mut out = String::new();
    let mut run = false;
    for c in name.chars() {
        if c.is_ascii_alphanumeric() || matches!(c, '.' | '_' | '-') {
            out.push(c);
            run = false;
        } else if !run {
            out.push('_');
            run = true;
        }
    }
    if out.is_empty() { "file".into() } else { out }
}

fn contains(haystack: &[u8], needle: &[u8]) -> bool {
    haystack
        .windows(needle.len())
        .any(|window| window == needle)
}

fn request_head(
    verb: &str,
    fleet: &str,
    path: &str,
    cookies: Option<&str>,
    csrf: Option<&str>,
) -> Result<String, RequestError> {
    if !valid_fleet(fleet)
        || !allowed_path(path)
        || csrf.is_some_and(|token| !valid_cookie_value(token))
    {
        return Err(RequestError::Malformed);
    }
    let mut head = format!("{verb} /{fleet}{path} HTTP/1.1\r\nHost: localhost\r\n");
    if let Some(cookies) = cookies {
        let cookie = fleet_cookie(cookies, fleet).ok_or(RequestError::Unpaired)?;
        head.push_str(&format!("Cookie: {cookie}\r\n"));
    }
    if let Some(token) = csrf {
        head.push_str(&format!("X-Hand-CSRF: {token}\r\n"));
    }
    Ok(head)
}

fn allowed_path(path: &str) -> bool {
    if !path
        .bytes()
        .all(|byte| (0x21..=0x7e).contains(&byte) && byte != b'#')
    {
        return false;
    }
    let base = path.split('?').next().unwrap_or_default();
    (base == "/alerts/feed" || base.starts_with("/api/v1/"))
        && base[1..].split('/').all(|segment| {
            let segment = segment.to_ascii_lowercase();
            !matches!(segment.replace("%2e", ".").as_str(), "" | "." | "..")
                && !segment.contains("%2f")
                && !segment.contains("%5c")
                && !segment.contains('\\')
        })
}

pub(crate) fn unpaired_403(head: &[u8]) -> bool {
    let Ok(text) = std::str::from_utf8(head) else {
        return false;
    };
    let mut lines = text.split("\r\n");
    let Some(status) = lines.next() else {
        return false;
    };
    if status.split_whitespace().nth(1) != Some("403") {
        return false;
    }
    lines.any(|line| {
        let Some((name, value)) = line.split_once(':') else {
            return false;
        };
        name.eq_ignore_ascii_case("x-hand-error") && {
            let value = value.trim().to_ascii_lowercase();
            value.contains("no longer paired") || value.contains("no%20longer%20paired")
        }
    })
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Response {
    pub status: u16,
    pub content_type: Option<String>,
    pub cursor: Option<String>,
    pub error: Option<String>,
    pub content_range: Option<String>,
    pub body: Vec<u8>,
}

pub fn range_of(response: &Response, from: u64, to: u64) -> Result<&[u8], RequestError> {
    let length = to
        .checked_sub(from)
        .and_then(|span| span.checked_add(1))
        .ok_or(RequestError::Malformed)?;
    let names = format!("bytes {from}-{to}/");
    let right_range = response
        .content_range
        .as_deref()
        .is_some_and(|range| range.starts_with(&names));
    if response.status != 206 || !right_range || response.body.len() as u64 != length {
        return Err(RequestError::Malformed);
    }
    Ok(&response.body)
}

pub async fn exchange(dialer: &Dialer, request: &Request) -> Result<Response, RequestError> {
    let deadline = Instant::now() + request.timeout;
    let (mut send, mut recv) = match timeout_at(deadline, dialer.open_with(&request.bytes)).await {
        Ok(opened) => opened?,
        Err(_) if dialer.notice() == Notice::Busy => return Err(RequestError::Busy),
        Err(_) => return Err(RequestError::TimedOut),
    };
    let _ = send.finish();
    let read = async {
        let mut parser = Parser::new(request.max_body, request.by_length);
        let mut chunk = [0u8; 16 * 1024];
        loop {
            match recv.read(&mut chunk).await {
                Ok(0) => break,
                Ok(n) => {
                    if parser.push(&chunk[..n])? {
                        break;
                    }
                }
                Err(error) => return Err(read_failure(&error, dialer)),
            }
        }
        parser.finish()
    };
    timeout_at(deadline, read)
        .await
        .map_err(|_| RequestError::TimedOut)?
}

fn read_failure(error: &ReadError, dialer: &Dialer) -> RequestError {
    match codes::read_code(error) {
        Some(codes::BOARD_UNREACHABLE) if dialer.notice() == Notice::BoardUnreachable => {
            RequestError::BoardNotRunning
        }
        Some(codes::STREAM_IDLE) => RequestError::TimedOut,
        _ => RequestError::Lost,
    }
}

pub const MAX_EVENT: usize = 256 * 1024;
const MAX_EVENT_NAME: usize = 64;

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct SseEvent {
    pub name: String,
    pub data: String,
}

pub struct SseStream {
    send: Option<StreamSend>,
    recv: StreamRecv,
    body: StreamBody,
}

impl SseStream {
    pub async fn open(
        dialer: &Dialer,
        request: &Request,
        watchdog: Duration,
    ) -> Result<Self, RequestError> {
        let (send, mut recv) = timeout(watchdog, dialer.open_with(&request.bytes))
            .await
            .map_err(|_| RequestError::TimedOut)?
            .map_err(RequestError::from)?;
        let mut input = Vec::new();
        let mut chunk = [0u8; 16 * 1024];
        let end = loop {
            if let Some(end) = find(&input, b"\r\n\r\n") {
                break end;
            }
            if input.len() >= MAX_HEAD {
                return Err(RequestError::Malformed);
            }
            let read = timeout(watchdog, recv.read(&mut chunk))
                .await
                .map_err(|_| RequestError::TimedOut)?
                .map_err(|error| read_failure(&error, dialer))?;
            if read == 0 {
                return Err(RequestError::Lost);
            }
            input.extend_from_slice(&chunk[..read]);
        };
        if unpaired_403(&input[..end]) {
            return Err(RequestError::Unpaired);
        }
        let head = parse_head(&input[..end]).ok_or(RequestError::Malformed)?;
        if head.status != 200 || !event_stream(&head) {
            return Err(RequestError::Malformed);
        }
        let tail = input.split_off(end + 4);
        let mut body = StreamBody::new(&head);
        body.feed(&tail)?;
        Ok(Self {
            send: Some(send),
            recv,
            body,
        })
    }

    pub async fn next(&mut self, watchdog: Duration) -> Result<SseEvent, RequestError> {
        loop {
            if let Some(event) = self.body.next_event()? {
                return Ok(event);
            }
            if self.body.done() {
                return Err(RequestError::Lost);
            }
            let mut chunk = [0u8; 16 * 1024];
            let read = timeout(watchdog, self.recv.read(&mut chunk))
                .await
                .map_err(|_| RequestError::TimedOut)?
                .map_err(|_| RequestError::Lost)?;
            if read == 0 {
                return Err(RequestError::Lost);
            }
            self.body.feed(&chunk[..read])?;
        }
    }
}

impl Drop for SseStream {
    fn drop(&mut self) {
        self.recv.stop();
        if let Some(send) = self.send.as_mut() {
            send.reset();
        }
    }
}

fn event_stream(head: &Head) -> bool {
    head.content_type.as_deref().is_some_and(|value| {
        value
            .split(';')
            .next()
            .is_some_and(|kind| kind.trim().eq_ignore_ascii_case("text/event-stream"))
    })
}

#[derive(Clone, Copy)]
enum BodyStage {
    Size,
    Data(usize),
    DataEnd,
    Trailers,
    Length(usize),
    Close,
    Done,
}

struct StreamBody {
    input: Vec<u8>,
    body: Vec<u8>,
    stage: BodyStage,
}

impl StreamBody {
    fn new(head: &Head) -> Self {
        let stage = if head.chunked {
            BodyStage::Size
        } else if let Some(length) = head.length {
            if length == 0 {
                BodyStage::Done
            } else {
                BodyStage::Length(length)
            }
        } else {
            BodyStage::Close
        };
        Self {
            input: Vec::new(),
            body: Vec::new(),
            stage,
        }
    }

    fn done(&self) -> bool {
        matches!(self.stage, BodyStage::Done)
    }

    fn feed(&mut self, data: &[u8]) -> Result<(), RequestError> {
        self.input.extend_from_slice(data);
        loop {
            match self.stage {
                BodyStage::Size => {
                    let Some(end) = find(&self.input, b"\r\n") else {
                        if self.input.len() > MAX_LINE {
                            return Err(RequestError::Malformed);
                        }
                        break;
                    };
                    let line = std::str::from_utf8(&self.input[..end])
                        .map_err(|_| RequestError::Malformed)?;
                    let digits = line.split(';').next().unwrap_or_default();
                    if digits.is_empty()
                        || digits.len() > 16
                        || !digits.bytes().all(|byte| byte.is_ascii_hexdigit())
                    {
                        return Err(RequestError::Malformed);
                    }
                    let size =
                        usize::from_str_radix(digits, 16).map_err(|_| RequestError::Malformed)?;
                    self.input.drain(..end + 2);
                    self.stage = if size == 0 {
                        BodyStage::Trailers
                    } else if size > MAX_EVENT {
                        return Err(RequestError::TooLarge);
                    } else {
                        BodyStage::Data(size)
                    };
                }
                BodyStage::Data(left) => {
                    let take = left.min(self.input.len());
                    self.body.extend(self.input.drain(..take));
                    if take < left {
                        self.stage = BodyStage::Data(left - take);
                        return Ok(());
                    }
                    self.stage = BodyStage::DataEnd;
                }
                BodyStage::DataEnd => {
                    if self.input.len() < 2 {
                        return Ok(());
                    }
                    if !self.input.starts_with(b"\r\n") {
                        return Err(RequestError::Malformed);
                    }
                    self.input.drain(..2);
                    self.stage = BodyStage::Size;
                }
                BodyStage::Trailers => {
                    let Some(end) = find(&self.input, b"\r\n") else {
                        if self.input.len() > MAX_HEAD {
                            return Err(RequestError::Malformed);
                        }
                        break;
                    };
                    let empty = end == 0;
                    self.input.drain(..end + 2);
                    if empty {
                        self.stage = BodyStage::Done;
                        break;
                    }
                }
                BodyStage::Length(left) => {
                    let take = left.min(self.input.len());
                    self.body.extend(self.input.drain(..take));
                    if take < left {
                        self.stage = BodyStage::Length(left - take);
                        return Ok(());
                    }
                    self.stage = BodyStage::Done;
                }
                BodyStage::Close => {
                    self.body.append(&mut self.input);
                    return Ok(());
                }
                BodyStage::Done => break,
            }
        }
        Ok(())
    }

    fn next_event(&mut self) -> Result<Option<SseEvent>, RequestError> {
        loop {
            let lf = find(&self.body, b"\n\n").map(|end| (end, 2));
            let crlf = find(&self.body, b"\r\n\r\n").map(|end| (end, 4));
            let delimiter = match (lf, crlf) {
                (Some(lf), Some(crlf)) => Some(if lf.0 <= crlf.0 { lf } else { crlf }),
                (lf, crlf) => lf.or(crlf),
            };
            let Some((end, length)) = delimiter else {
                return if self.body.len() > MAX_EVENT {
                    Err(RequestError::TooLarge)
                } else {
                    Ok(None)
                };
            };
            let block: Vec<u8> = self.body.drain(..end + length).collect();
            let text = std::str::from_utf8(&block[..end]).map_err(|_| RequestError::Malformed)?;
            let mut name = String::new();
            let mut data = String::new();
            for line in text.split('\n') {
                let line = line.strip_suffix('\r').unwrap_or(line);
                if line.is_empty() || line.starts_with(':') {
                    continue;
                }
                let (field, value) = line.split_once(':').unwrap_or((line, ""));
                let value = value.strip_prefix(' ').unwrap_or(value);
                match field {
                    "event" if name.is_empty() => {
                        name = value
                            .chars()
                            .filter(|c| !c.is_control())
                            .take(MAX_EVENT_NAME)
                            .collect()
                    }
                    "data" => {
                        if !data.is_empty() {
                            data.push('\n');
                        }
                        data.push_str(value);
                    }
                    _ => {}
                }
            }
            if data.len() > MAX_EVENT {
                return Err(RequestError::TooLarge);
            }
            if !name.is_empty() {
                return Ok(Some(SseEvent { name, data }));
            }
        }
    }
}

struct Head {
    status: u16,
    length: Option<usize>,
    chunked: bool,
    content_type: Option<String>,
    cursor: Option<String>,
    error: Option<String>,
    content_range: Option<String>,
}

fn parse_head(head: &[u8]) -> Option<Head> {
    let text = std::str::from_utf8(head).ok()?;
    let mut lines = text.split("\r\n");
    let mut status = lines.next()?.split(' ');
    if status.next()? != "HTTP/1.1" {
        return None;
    }
    let code = status.next()?;
    if code.len() != 3 {
        return None;
    }
    let status: u16 = code.parse().ok()?;
    if !(200..600).contains(&status) {
        return None;
    }
    let mut parsed = Head {
        status,
        length: None,
        chunked: false,
        content_type: None,
        cursor: None,
        error: None,
        content_range: None,
    };
    for line in lines {
        let (name, value) = line.split_once(':')?;
        let value = value.trim();
        if name.eq_ignore_ascii_case("transfer-encoding") {
            if parsed.chunked || !value.eq_ignore_ascii_case("chunked") {
                return None;
            }
            parsed.chunked = true;
        } else if name.eq_ignore_ascii_case("content-length") {
            if parsed.length.is_some()
                || value.is_empty()
                || !value.bytes().all(|byte| byte.is_ascii_digit())
            {
                return None;
            }
            parsed.length = Some(value.parse().ok()?);
        } else if name.eq_ignore_ascii_case("content-type") {
            parsed.content_type.get_or_insert_with(|| value.to_owned());
        } else if name.eq_ignore_ascii_case("x-hand-cursor") {
            parsed.cursor.get_or_insert_with(|| value.to_owned());
        } else if name.eq_ignore_ascii_case("x-hand-error") {
            parsed.error.get_or_insert_with(|| value.to_owned());
        } else if name.eq_ignore_ascii_case("content-range") {
            parsed.content_range.get_or_insert_with(|| value.to_owned());
        }
    }
    (!(parsed.chunked && parsed.length.is_some())).then_some(parsed)
}

#[derive(Clone, Copy)]
enum Stage {
    Head,
    Body(usize),
    DataEnd,
    Size,
    Trailers,
    Close,
    Done,
}

struct Parser {
    input: Vec<u8>,
    stage: Stage,
    head: Option<Head>,
    body: Vec<u8>,
    max_body: usize,
    by_length: bool,
    trailers: usize,
}

impl Parser {
    fn new(max_body: usize, by_length: bool) -> Self {
        Self {
            input: Vec::new(),
            stage: Stage::Head,
            head: None,
            body: Vec::new(),
            max_body,
            by_length,
            trailers: 0,
        }
    }

    fn push(&mut self, data: &[u8]) -> Result<bool, RequestError> {
        self.input.extend_from_slice(data);
        loop {
            match self.stage {
                Stage::Done => return Ok(true),
                Stage::Head => {
                    let end = match find(&self.input, b"\r\n\r\n") {
                        Some(end) if end + 4 <= MAX_HEAD => end,
                        Some(_) => return Err(RequestError::Malformed),
                        None if self.input.len() >= MAX_HEAD => {
                            return Err(RequestError::Malformed);
                        }
                        None => return Ok(false),
                    };
                    if unpaired_403(&self.input[..end]) {
                        return Err(RequestError::Unpaired);
                    }
                    let head = parse_head(&self.input[..end]).ok_or(RequestError::Malformed)?;
                    if self.by_length && !matches!(head.status, 204 | 304) && head.length.is_none()
                    {
                        return Err(RequestError::Malformed);
                    }
                    self.input.drain(..end + 4);
                    self.stage = if matches!(head.status, 204 | 304) {
                        Stage::Done
                    } else if head.chunked {
                        Stage::Size
                    } else {
                        match head.length {
                            Some(0) => Stage::Done,
                            Some(length) if length > self.max_body => {
                                return Err(RequestError::TooLarge);
                            }
                            Some(length) => Stage::Body(length),
                            None => Stage::Close,
                        }
                    };
                    self.head = Some(head);
                }
                Stage::Body(left) => {
                    let take = left.min(self.input.len());
                    self.body.extend(self.input.drain(..take));
                    if take < left {
                        self.stage = Stage::Body(left - take);
                        return Ok(false);
                    }
                    let chunked = self.head.as_ref().is_some_and(|head| head.chunked);
                    self.stage = if chunked { Stage::DataEnd } else { Stage::Done };
                }
                Stage::DataEnd => {
                    if self.input.len() < 2 {
                        return Ok(false);
                    }
                    if !self.input.starts_with(b"\r\n") {
                        return Err(RequestError::Malformed);
                    }
                    self.input.drain(..2);
                    self.stage = Stage::Size;
                }
                Stage::Size => {
                    let Some(line) = self.take_line(MAX_LINE)? else {
                        return Ok(false);
                    };
                    let line = std::str::from_utf8(&line).map_err(|_| RequestError::Malformed)?;
                    let digits = line.split(';').next().unwrap_or_default();
                    if digits.is_empty()
                        || digits.len() > 16
                        || !digits.bytes().all(|byte| byte.is_ascii_hexdigit())
                    {
                        return Err(RequestError::Malformed);
                    }
                    let size =
                        usize::from_str_radix(digits, 16).map_err(|_| RequestError::Malformed)?;
                    self.stage = if size == 0 {
                        Stage::Trailers
                    } else if self.body.len().saturating_add(size) > self.max_body {
                        return Err(RequestError::TooLarge);
                    } else {
                        Stage::Body(size)
                    };
                }
                Stage::Trailers => {
                    let Some(line) = self.take_line(MAX_HEAD)? else {
                        return Ok(false);
                    };
                    self.trailers += line.len() + 2;
                    if self.trailers > MAX_HEAD {
                        return Err(RequestError::Malformed);
                    }
                    if line.is_empty() {
                        self.stage = Stage::Done;
                    }
                }
                Stage::Close => {
                    self.body.append(&mut self.input);
                    return if self.body.len() > self.max_body {
                        Err(RequestError::TooLarge)
                    } else {
                        Ok(false)
                    };
                }
            }
        }
    }

    fn take_line(&mut self, limit: usize) -> Result<Option<Vec<u8>>, RequestError> {
        let Some(end) = find(&self.input, b"\r\n") else {
            return if self.input.len() > limit {
                Err(RequestError::Malformed)
            } else {
                Ok(None)
            };
        };
        let line = self.input.drain(..end).collect();
        self.input.drain(..2);
        Ok(Some(line))
    }

    fn finish(self) -> Result<Response, RequestError> {
        match (self.stage, self.head) {
            (Stage::Done | Stage::Close, Some(head)) => Ok(Response {
                status: head.status,
                content_type: head.content_type,
                cursor: head.cursor,
                error: head.error,
                content_range: head.content_range,
                body: self.body,
            }),
            _ => Err(RequestError::Lost),
        }
    }
}

fn find(buffer: &[u8], needle: &[u8]) -> Option<usize> {
    buffer
        .windows(needle.len())
        .position(|window| window == needle)
}

#[cfg(test)]
mod tests {
    use super::*;

    const FLEET: &str = "f0123456789ab";

    #[test]
    fn every_failure_has_the_name_kotlin_reads() {
        let names = [
            (RequestError::Busy, "busy"),
            (RequestError::NoHost, "no_host"),
            (RequestError::Unreachable, "unreachable"),
            (RequestError::Unpaired, "unpaired"),
            (RequestError::Lost, "lost"),
            (RequestError::BoardNotRunning, "board_not_running"),
            (RequestError::TimedOut, "timed_out"),
            (RequestError::TooLarge, "too_large"),
            (RequestError::Malformed, "malformed"),
        ];
        for (error, name) in names {
            assert_eq!(error.name(), name);
        }
    }

    const COOKIES: &str = "a=b; hand_phone_f999999999999=other; hand_phone_f0123456789ab=abc.def";

    fn parse(chunks: &[&[u8]], max_body: usize) -> Result<Response, RequestError> {
        parse_with(chunks, max_body, false)
    }

    fn parse_with(
        chunks: &[&[u8]],
        max_body: usize,
        by_length: bool,
    ) -> Result<Response, RequestError> {
        let mut parser = Parser::new(max_body, by_length);
        for chunk in chunks {
            if parser.push(chunk)? {
                break;
            }
        }
        parser.finish()
    }

    fn bytewise(wire: &[u8], max_body: usize) -> Result<Response, RequestError> {
        let chunks: Vec<&[u8]> = wire.chunks(1).collect();
        parse(&chunks, max_body)
    }

    fn text(request: &Request) -> &str {
        std::str::from_utf8(&request.bytes).unwrap()
    }

    #[test]
    fn a_get_names_the_fleets_cookie_alone_and_closes_the_connection() {
        let request = Request::new(
            Method::Get,
            FLEET,
            "/api/v1/status",
            Some(COOKIES),
            None,
            b"",
        );
        assert_eq!(
            text(&request.unwrap()),
            "GET /f0123456789ab/api/v1/status HTTP/1.1\r\nHost: localhost\r\nCookie: hand_phone_f0123456789ab=abc.def\r\nConnection: close\r\n\r\n"
        );
    }

    #[test]
    fn a_post_carries_the_csrf_token_and_its_body_with_a_length() {
        let request = Request::new(
            Method::Post,
            FLEET,
            "/api/v1/message",
            Some(COOKIES),
            Some("tok123"),
            br#"{"text":"hi"}"#,
        );
        assert_eq!(
            text(&request.unwrap()),
            "POST /f0123456789ab/api/v1/message HTTP/1.1\r\nHost: localhost\r\nCookie: hand_phone_f0123456789ab=abc.def\r\nX-Hand-CSRF: tok123\r\nContent-Type: application/json\r\nContent-Length: 13\r\nConnection: close\r\n\r\n{\"text\":\"hi\"}"
        );
    }

    #[test]
    fn an_inbox_file_is_asked_for_by_its_name_and_its_bytes_come_back_whole() {
        let request = Request::new(
            Method::Get,
            FLEET,
            "/api/v1/inbox/20261121-101500-1-a.png",
            Some(COOKIES),
            None,
            b"",
        )
        .unwrap();
        assert!(
            text(&request).starts_with(
                "GET /f0123456789ab/api/v1/inbox/20261121-101500-1-a.png HTTP/1.1\r\n"
            )
        );
        let bytes: Vec<u8> = (0..=255u8).cycle().take(10 << 20).collect();
        let mut wire = format!(
            "HTTP/1.1 200 OK\r\nContent-Type: image/png\r\nContent-Length: {}\r\n\r\n",
            bytes.len()
        )
        .into_bytes();
        wire.extend_from_slice(&bytes);
        assert_eq!(parse(&[&wire], MAX_BODY).unwrap().body, bytes);
    }

    #[test]
    fn a_history_search_and_an_entry_keep_their_path_and_query_on_the_wire() {
        for (path, line) in [
            (
                "/api/v1/history/search?q=amber+%22kiln%22+kil*&limit=20",
                "GET /f0123456789ab/api/v1/history/search?q=amber+%22kiln%22+kil*&limit=20 HTTP/1.1\r\n",
            ),
            (
                "/api/v1/history/search?q=%C3%A9t%C3%A9+t12&limit=50",
                "GET /f0123456789ab/api/v1/history/search?q=%C3%A9t%C3%A9+t12&limit=50 HTTP/1.1\r\n",
            ),
            (
                "/api/v1/history/y412",
                "GET /f0123456789ab/api/v1/history/y412 HTTP/1.1\r\n",
            ),
            (
                "/api/v1/timeline?before=120",
                "GET /f0123456789ab/api/v1/timeline?before=120 HTTP/1.1\r\n",
            ),
        ] {
            let request = Request::new(Method::Get, FLEET, path, Some(COOKIES), None, b"").unwrap();
            assert!(text(&request).starts_with(line), "{path}");
            assert_eq!(timeout_of(Method::Get, path), REQUEST_TIMEOUT, "{path}");
        }
        for path in [
            "/api/v1/history/../status",
            "/api/v1/history/%2e%2e/status",
            "/api/v1/history/a%2fb",
            "/api/v1/history/search?q=a b",
            "/api/v1/history/search?q=a\r\nX: y",
        ] {
            assert_eq!(
                Request::new(Method::Get, FLEET, path, Some(COOKIES), None, b"").map(|_| ()),
                Err(RequestError::Malformed),
                "{path}"
            );
        }
    }

    #[test]
    fn a_document_folder_file_raw_and_window_keep_their_path_and_query_on_the_wire() {
        for (path, line) in [
            (
                "/api/v1/doc/reports/t1",
                "GET /f0123456789ab/api/v1/doc/reports/t1 HTTP/1.1\r\n",
            ),
            (
                "/api/v1/doc/reports/t1?page=2",
                "GET /f0123456789ab/api/v1/doc/reports/t1?page=2 HTTP/1.1\r\n",
            ),
            (
                "/api/v1/doc/reports/a%20b%C3%A9.md?raw",
                "GET /f0123456789ab/api/v1/doc/reports/a%20b%C3%A9.md?raw HTTP/1.1\r\n",
            ),
            (
                "/api/v1/doc/reports/t1/notes.txt?from=501&lines=500",
                "GET /f0123456789ab/api/v1/doc/reports/t1/notes.txt?from=501&lines=500 HTTP/1.1\r\n",
            ),
            (
                "/api/v1/doc/reports/t1/notes.txt?from=1&lines=299",
                "GET /f0123456789ab/api/v1/doc/reports/t1/notes.txt?from=1&lines=299 HTTP/1.1\r\n",
            ),
            (
                "/api/v1/doc/reports/p%20q.png?raw",
                "GET /f0123456789ab/api/v1/doc/reports/p%20q.png?raw HTTP/1.1\r\n",
            ),
        ] {
            let request = Request::new(Method::Get, FLEET, path, Some(COOKIES), None, b"").unwrap();
            assert!(text(&request).starts_with(line), "{path}");
            assert_eq!(timeout_of(Method::Get, path), REQUEST_TIMEOUT, "{path}");
        }
        for path in [
            "/api/v1/doc/../status",
            "/api/v1/doc/reports/%2e%2e/status",
            "/api/v1/doc/reports/a%2fb.md",
            "/api/v1/doc/reports/a%5Cb.md",
            "/api/v1/doc/reports/a b.md",
            "/api/v1/doc/reports//a.md",
            "/api/v1/doc/a.md#top",
        ] {
            assert_eq!(
                Request::new(Method::Get, FLEET, path, Some(COOKIES), None, b"").map(|_| ()),
                Err(RequestError::Malformed),
                "{path}"
            );
        }
    }

    #[test]
    fn an_alerts_read_keeps_its_path_and_cursor_query_on_the_wire() {
        for (path, line) in [
            (
                "/api/v1/alerts",
                "GET /f0123456789ab/api/v1/alerts HTTP/1.1\r\n",
            ),
            (
                "/api/v1/alerts?since=c1.abc-_",
                "GET /f0123456789ab/api/v1/alerts?since=c1.abc-_ HTTP/1.1\r\n",
            ),
        ] {
            let request = Request::new(Method::Get, FLEET, path, Some(COOKIES), None, b"").unwrap();
            assert!(text(&request).starts_with(line), "{path}");
            assert_eq!(timeout_of(Method::Get, path), REQUEST_TIMEOUT, "{path}");
        }
    }

    #[test]
    fn the_models_read_and_the_model_switch_keep_their_method_and_path_on_the_wire() {
        let models = Request::new(
            Method::Get,
            FLEET,
            "/api/v1/models",
            Some(COOKIES),
            None,
            b"",
        )
        .unwrap();
        assert!(text(&models).starts_with("GET /f0123456789ab/api/v1/models HTTP/1.1\r\n"));
        let switch = Request::new(
            Method::Post,
            FLEET,
            "/api/v1/supervisor/switch",
            Some(COOKIES),
            Some("tok123"),
            br#"{"ref":"s1","model":"opus"}"#,
        )
        .unwrap();
        assert!(
            text(&switch).starts_with("POST /f0123456789ab/api/v1/supervisor/switch HTTP/1.1\r\n")
        );
        assert_eq!(
            timeout_of(Method::Post, "/api/v1/supervisor/switch"),
            REQUEST_TIMEOUT
        );
    }

    fn split(request: &Request) -> (String, Vec<u8>) {
        let at = request
            .bytes
            .windows(4)
            .position(|w| w == b"\r\n\r\n")
            .unwrap()
            + 4;
        (
            String::from_utf8(request.bytes[..at].to_vec()).unwrap(),
            request.bytes[at..].to_vec(),
        )
    }

    #[test]
    fn an_upload_is_one_multipart_file_with_its_length_and_its_bytes_whole() {
        let bytes: Vec<u8> = (0..=255u8).cycle().take(MAX_UPLOAD).collect();
        let request = Request::upload(FLEET, COOKIES, "tok123", "shot one.png", &bytes).unwrap();
        let (head, body) = split(&request);
        assert!(head.starts_with("POST /f0123456789ab/api/v1/inbox HTTP/1.1\r\n"));
        assert!(head.contains("\r\nCookie: hand_phone_f0123456789ab=abc.def\r\n"));
        assert!(head.contains("\r\nX-Hand-CSRF: tok123\r\n"));
        assert!(head.contains("\r\nContent-Type: multipart/form-data; boundary=handboundary\r\n"));
        assert!(head.contains(&format!("\r\nContent-Length: {}\r\n", body.len())));
        let open = b"--handboundary\r\nContent-Disposition: form-data; name=\"file\"; filename=\"shot_one.png\"\r\nContent-Type: application/octet-stream\r\n\r\n";
        let close = b"\r\n--handboundary--\r\n";
        assert!(body.starts_with(open));
        assert!(body.ends_with(close));
        assert_eq!(&body[open.len()..body.len() - close.len()], &bytes[..]);
        assert_eq!(request.timeout, UPLOAD_TIMEOUT);
        assert!(UPLOAD_TIMEOUT > REQUEST_TIMEOUT);
        assert_eq!(MAX_UPLOAD, 10 * 1024 * 1024);
    }

    fn timeout_of(method: Method, path: &str) -> Duration {
        Request::new(method, FLEET, path, Some(COOKIES), Some("tok123"), b"")
            .unwrap()
            .timeout
    }

    #[test]
    fn a_skills_read_and_a_sync_outlast_the_boards_five_minute_limit() {
        assert!(SKILLS_TIMEOUT > Duration::from_secs(300));
        assert_eq!(timeout_of(Method::Get, "/api/v1/skills"), SKILLS_TIMEOUT);
        assert_eq!(
            timeout_of(Method::Post, "/api/v1/skills/sync"),
            SKILLS_TIMEOUT
        );
        assert_eq!(
            timeout_of(Method::Get, "/api/v1/skills?scope=project&project=web"),
            SKILLS_TIMEOUT
        );
    }

    #[test]
    fn every_other_request_keeps_the_ordinary_limit() {
        for path in [
            "/api/v1/status",
            "/api/v1/skill",
            "/api/v1/skillsx",
            "/api/v1/skills/update",
            "/api/v1/skills/sync",
            "/alerts/feed",
        ] {
            assert_eq!(timeout_of(Method::Get, path), REQUEST_TIMEOUT, "{path}");
        }
        assert_eq!(timeout_of(Method::Post, "/api/v1/skills"), REQUEST_TIMEOUT);
        assert_eq!(
            timeout_of(Method::Post, "/api/v1/skills/update"),
            REQUEST_TIMEOUT
        );
    }

    #[test]
    fn an_upload_over_ten_mib_is_refused_before_it_is_built() {
        let bytes = vec![0u8; MAX_UPLOAD + 1];
        assert_eq!(
            Request::upload(FLEET, COOKIES, "tok", "a.bin", &bytes).map(|_| ()),
            Err(RequestError::TooLarge)
        );
        assert!(Request::upload(FLEET, COOKIES, "tok", "a.bin", &bytes[1..]).is_ok());
    }

    #[test]
    fn a_boundary_that_the_file_contains_is_never_used() {
        let mut bytes = b"x--handboundary".to_vec();
        bytes.extend_from_slice(b"--handboundary1");
        let request = Request::upload(FLEET, COOKIES, "tok", "a.bin", &bytes).unwrap();
        let (head, body) = split(&request);
        assert!(head.contains("boundary=handboundary2\r\n"));
        assert!(body.starts_with(b"--handboundary2\r\n"));
        assert!(body.ends_with(b"\r\n--handboundary2--\r\n"));
    }

    #[test]
    fn an_upload_name_cannot_split_a_header_or_close_its_quote() {
        for (name, kept) in [
            ("a\"b\r\nX: y.png", "a_b_X_y.png"),
            ("..\\x/y z.txt", ".._x_y_z.txt"),
            ("\u{e9}\u{e9}", "_"),
            ("", "file"),
        ] {
            let request = Request::upload(FLEET, COOKIES, "tok", name, b"x").unwrap();
            let (_, body) = split(&request);
            let want = format!("filename=\"{kept}\"\r\n");
            assert!(
                std::str::from_utf8(&body).unwrap().contains(&want),
                "{name:?}"
            );
        }
    }

    #[test]
    fn an_upload_without_a_valid_csrf_token_is_refused() {
        for token in ["", "a\r\nb"] {
            assert_eq!(
                Request::upload(FLEET, COOKIES, token, "a.bin", b"x").map(|_| ()),
                Err(RequestError::Malformed)
            );
        }
        assert_eq!(
            Request::upload(FLEET, "a=b", "tok", "a.bin", b"x").map(|_| ()),
            Err(RequestError::Unpaired)
        );
    }

    #[test]
    fn a_request_that_could_leave_its_fleet_or_split_a_header_is_refused() {
        let new = |fleet: &str, path: &str, cookies: &str, csrf: Option<&str>| {
            Request::new(Method::Get, fleet, path, Some(cookies), csrf, b"").map(|_| ())
        };
        let ok = "/api/v1/ok";
        assert_eq!(new(FLEET, ok, COOKIES, None), Ok(()));
        for (fleet, path, cookies, csrf) in [
            ("bad", ok, "hand_phone_bad=abc", None),
            (FLEET, "api/v1/ok", COOKIES, None),
            (FLEET, "/api/v1/a b", COOKIES, None),
            (FLEET, "/api/v1/a\r\nX: y", COOKIES, None),
            (FLEET, "/api/v1/a#b", COOKIES, None),
            (FLEET, ok, COOKIES, Some("a\r\nb")),
            (FLEET, ok, COOKIES, Some("")),
        ] {
            assert_eq!(
                new(fleet, path, cookies, csrf),
                Err(RequestError::Malformed),
                "{path} {csrf:?}"
            );
        }
        assert_eq!(
            Request::new(Method::Get, FLEET, ok, Some(COOKIES), None, b"x").map(|_| ()),
            Err(RequestError::Malformed)
        );
    }

    #[test]
    fn only_a_missing_fleet_cookie_is_unpaired() {
        for cookies in [
            "hand_phone_f999999999999=abc",
            "a=b",
            "",
            "hand_phone_f0123456789ab=a\"b",
        ] {
            assert_eq!(
                Request::new(Method::Get, FLEET, "/api/v1/ok", Some(cookies), None, b"")
                    .map(|_| ()),
                Err(RequestError::Unpaired),
                "{cookies}"
            );
        }
    }

    #[test]
    fn only_the_feed_and_the_api_are_reachable_and_never_by_a_dotted_path() {
        let path =
            |path: &str| Request::new(Method::Get, FLEET, path, Some(COOKIES), None, b"").is_ok();
        for allowed in [
            "/alerts/feed",
            "/alerts/feed?",
            "/alerts/feed?after=7&wait=25",
            "/api/v1/status",
            "/api/v1/task/t1?since=a/../b",
            "/api/v1/supervisor/keys",
        ] {
            assert!(path(allowed), "{allowed}");
        }
        for refused in [
            "/",
            "/pair",
            "/alerts",
            "/alerts/feed/x",
            "/alerts/feedx",
            "/api/v1",
            "/api/v1/",
            "/api/v2/status",
            "/api/v1x/status",
            "/api/v1//status",
            "/api/v1/status/",
            "/api/v1/./status",
            "/api/v1/../pair",
            "/api/v1/%2e%2e/pair",
            "/api/v1/%2E/status",
            "/api/v1/.%2e/pair",
            "/api/v1/..%2fpair",
            "/api/v1/..%5cpair",
            "/api/v1/..\\pair",
            "/alerts/../api/v1/status",
        ] {
            assert!(!path(refused), "{refused}");
        }
    }

    #[test]
    fn a_length_answer_is_read_across_any_split_with_its_headers() {
        let wire = b"HTTP/1.1 200 OK\r\nContent-Type: application/json; charset=utf-8\r\nX-Hand-Cursor: c7\r\nContent-Length: 5\r\nConnection: close\r\n\r\nhello";
        for response in [bytewise(wire, 100).unwrap(), parse(&[wire], 100).unwrap()] {
            assert_eq!(response.status, 200);
            assert_eq!(
                response.content_type.as_deref(),
                Some("application/json; charset=utf-8")
            );
            assert_eq!(response.cursor.as_deref(), Some("c7"));
            assert_eq!(response.error, None);
            assert_eq!(response.body, b"hello");
        }
    }

    #[test]
    fn a_chunked_answer_is_joined_and_its_extensions_and_trailers_are_dropped() {
        let wire = b"HTTP/1.1 200 OK\r\nTransfer-Encoding: Chunked\r\n\r\n5;ext=1\r\nhello\r\nB\r\n, the board\r\n0\r\nX-Trailer: 1\r\n\r\n";
        for response in [bytewise(wire, 100).unwrap(), parse(&[wire], 100).unwrap()] {
            assert_eq!(response.body, b"hello, the board");
        }
    }

    #[test]
    fn a_304_and_an_empty_body_end_at_the_head() {
        let wire = b"HTTP/1.1 304 Not Modified\r\nX-Hand-Cursor: c7\r\n\r\n";
        let response = bytewise(wire, 100).unwrap();
        assert_eq!((response.status, response.body.len()), (304, 0));
        assert_eq!(response.cursor.as_deref(), Some("c7"));
        let empty = parse(&[b"HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n"], 100).unwrap();
        assert!(empty.body.is_empty());
        let sized = b"HTTP/1.1 304 Not Modified\r\nContent-Length: 12\r\n\r\n";
        let response = bytewise(sized, 100).unwrap();
        assert_eq!((response.status, response.body.len()), (304, 0));
    }

    #[test]
    fn an_answer_with_no_length_ends_when_the_stream_does() {
        let response = parse(&[b"HTTP/1.1 200 OK\r\n\r\nab", b"cd"], 100).unwrap();
        assert_eq!(response.body, b"abcd");
    }

    #[test]
    fn a_403_that_says_no_longer_paired_is_unpaired_whatever_follows_its_head() {
        let gone = "X-Hand-Error: This%20phone%20is%20no%20longer%20paired";
        let cases = [
            (
                "complete",
                format!("HTTP/1.1 403 Forbidden\r\n{gone}\r\nContent-Length: 0\r\n\r\n"),
            ),
            (
                "truncated body",
                format!("HTTP/1.1 403 Forbidden\r\n{gone}\r\nContent-Length: 100\r\n\r\nabc"),
            ),
            (
                "oversize body",
                format!("HTTP/1.1 403 Forbidden\r\n{gone}\r\nContent-Length: 99999\r\n\r\n"),
            ),
            (
                "bad chunk",
                format!(
                    "HTTP/1.1 403 Forbidden\r\n{gone}\r\nTransfer-Encoding: chunked\r\n\r\nzz\r\n"
                ),
            ),
            (
                "odd transfer encoding",
                format!("HTTP/1.1 403 Forbidden\r\n{gone}\r\nTransfer-Encoding: gzip\r\n\r\n"),
            ),
            (
                "length and chunked",
                format!(
                    "HTTP/1.1 403 Forbidden\r\n{gone}\r\nTransfer-Encoding: chunked\r\nContent-Length: 0\r\n\r\n"
                ),
            ),
            (
                "second error line",
                format!(
                    "HTTP/1.1 403 Forbidden\r\nX-Hand-Error: other\r\n{gone}\r\nContent-Length: 0\r\n\r\n"
                ),
            ),
        ];
        for (name, wire) in cases {
            for by_length in [false, true] {
                assert_eq!(
                    parse_with(&[wire.as_bytes()], 10, by_length),
                    Err(RequestError::Unpaired),
                    "{name}"
                );
            }
            assert_eq!(
                bytewise(wire.as_bytes(), 10),
                Err(RequestError::Unpaired),
                "{name}"
            );
        }
    }

    #[test]
    fn any_other_refusal_is_an_answer_with_its_error_header() {
        let other = parse(
            &[b"HTTP/1.1 403 Forbidden\r\nX-Hand-Error: Pair%20this%20phone%20first\r\nContent-Length: 0\r\n\r\n"],
            100,
        )
        .unwrap();
        assert_eq!(other.status, 403);
        assert_eq!(other.error.as_deref(), Some("Pair%20this%20phone%20first"));
        for wire in [
            &b"HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\n\r\n"[..],
            b"HTTP/1.1 200 OK\r\nX-Hand-Error: no longer paired\r\nContent-Length: 0\r\n\r\n",
            b"HTTP/1.1 404 Not Found\r\nX-Hand-Error: no longer paired\r\nContent-Length: 0\r\n\r\n",
        ] {
            assert!(parse(&[wire], 100).is_ok());
        }
    }

    #[test]
    fn a_feed_style_request_takes_a_length_and_nothing_else() {
        let by_length = |wire: &[u8]| parse_with(&[wire], 100, true);
        assert_eq!(
            by_length(b"HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\nhi")
                .unwrap()
                .body,
            b"hi"
        );
        assert_eq!(
            by_length(b"HTTP/1.1 304 Not Modified\r\n\r\n")
                .unwrap()
                .status,
            304
        );
        for wire in [
            &b"HTTP/1.1 200 OK\r\n\r\nhi"[..],
            b"HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n2\r\nhi\r\n0\r\n\r\n",
        ] {
            assert_eq!(by_length(wire), Err(RequestError::Malformed));
            assert!(parse(&[wire], 100).is_ok());
        }
    }

    #[test]
    fn a_body_over_the_cap_is_too_large_however_it_is_framed() {
        let declared = b"HTTP/1.1 200 OK\r\nContent-Length: 11\r\n\r\n";
        assert_eq!(parse(&[declared], 10), Err(RequestError::TooLarge));
        let exact = b"HTTP/1.1 200 OK\r\nContent-Length: 10\r\n\r\n0123456789";
        assert_eq!(parse(&[exact], 10).unwrap().body.len(), 10);
        let chunked = b"HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n6\r\n012345\r\n5\r\n67890\r\n0\r\n\r\n";
        assert_eq!(parse(&[chunked], 10), Err(RequestError::TooLarge));
        assert_eq!(parse(&[chunked], 11).unwrap().body.len(), 11);
        let open = [&b"HTTP/1.1 200 OK\r\n\r\n01234"[..], b"567890"];
        assert_eq!(parse(&open, 10), Err(RequestError::TooLarge));
    }

    #[test]
    fn an_answer_that_breaks_http_is_malformed() {
        let cases: [(&str, &[u8]); 14] = [
            ("http 1.0", b"HTTP/1.0 200 OK\r\nContent-Length: 0\r\n\r\n"),
            ("short code", b"HTTP/1.1 20 OK\r\n\r\n"),
            ("word code", b"HTTP/1.1 abc OK\r\n\r\n"),
            ("informational", b"HTTP/1.1 100 Continue\r\n\r\n"),
            (
                "two lengths",
                b"HTTP/1.1 200 OK\r\nContent-Length: 1\r\nContent-Length: 1\r\n\r\nx",
            ),
            (
                "signed length",
                b"HTTP/1.1 200 OK\r\nContent-Length: -1\r\n\r\n",
            ),
            (
                "length and chunked",
                b"HTTP/1.1 200 OK\r\nContent-Length: 1\r\nTransfer-Encoding: chunked\r\n\r\nx",
            ),
            (
                "gzip",
                b"HTTP/1.1 200 OK\r\nTransfer-Encoding: gzip, chunked\r\n\r\n",
            ),
            (
                "header without colon",
                b"HTTP/1.1 200 OK\r\nno colon\r\n\r\n",
            ),
            ("not utf-8", b"HTTP/1.1 200 OK\r\nX: \xff\r\n\r\n"),
            (
                "chunk size not hex",
                b"HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\nzz\r\n",
            ),
            (
                "chunk size signed",
                b"HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n+5\r\nhello\r\n",
            ),
            (
                "chunk size empty",
                b"HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n\r\n",
            ),
            (
                "chunk without crlf",
                b"HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n2\r\nhiXX",
            ),
        ];
        for (name, wire) in cases {
            assert_eq!(parse(&[wire], 100), Err(RequestError::Malformed), "{name}");
        }
        let head_of = |size: usize| {
            let mut head = b"HTTP/1.1 200 OK\r\nX: ".to_vec();
            head.resize(size - 4, b'a');
            head.extend_from_slice(b"\r\n\r\n");
            head
        };
        assert!(parse(&[&head_of(MAX_HEAD)], 100).is_ok());
        assert_eq!(
            parse(&[&head_of(MAX_HEAD + 1)], 100),
            Err(RequestError::Malformed)
        );
        let mut trailers = b"HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n0\r\n".to_vec();
        for _ in 0..MAX_HEAD / 100 + 1 {
            trailers.extend_from_slice(&[b"X: ".as_slice(), &[b'a'; 95], b"\r\n"].concat());
        }
        trailers.extend_from_slice(b"\r\n");
        let pieces: Vec<&[u8]> = trailers.chunks(1000).collect();
        assert_eq!(parse(&pieces, 100), Err(RequestError::Malformed));
        let endless_head = vec![b'a'; MAX_HEAD + 1];
        assert_eq!(parse(&[&endless_head], 100), Err(RequestError::Malformed));
        let mut endless_size = b"HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n".to_vec();
        endless_size.extend(vec![b'1'; MAX_LINE + 1]);
        assert_eq!(parse(&[&endless_size], 100), Err(RequestError::Malformed));
    }

    #[test]
    fn a_stream_that_ends_before_the_answer_is_complete_is_lost() {
        for (name, wire) in [
            ("nothing", &b""[..]),
            ("mid head", b"HTTP/1.1 200 OK\r\nContent-Le"),
            (
                "mid body",
                b"HTTP/1.1 200 OK\r\nContent-Length: 5\r\n\r\nhel",
            ),
            (
                "mid chunk",
                b"HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n5\r\nhel",
            ),
            (
                "no last chunk",
                b"HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n2\r\nhi\r\n",
            ),
            (
                "mid trailers",
                b"HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n0\r\nX: 1\r\n",
            ),
        ] {
            assert_eq!(parse(&[wire], 100), Err(RequestError::Lost), "{name}");
        }
    }

    #[test]
    fn open_failures_keep_their_kind_and_a_missing_host_is_its_own() {
        assert_eq!(RequestError::from(OpenError::Busy), RequestError::Busy);
        assert_eq!(RequestError::from(OpenError::Lost), RequestError::Lost);
        assert_eq!(
            RequestError::from(OpenError::Unreachable),
            RequestError::Unreachable
        );
        assert_eq!(
            RequestError::from(OpenError::NotConfigured),
            RequestError::NoHost
        );
    }

    #[test]
    fn a_meta_request_is_host_level_and_names_the_fleets_cookie() {
        let request = Request::host(Method::Get, FLEET, "/api/v1/meta", COOKIES).unwrap();
        assert_eq!(
            text(&request),
            "GET /api/v1/meta HTTP/1.1\r\nHost: localhost\r\nCookie: hand_phone_f0123456789ab=abc.def\r\nConnection: close\r\n\r\n"
        );
        for (method, path, cookies) in [
            (Method::Post, "/api/v1/meta", COOKIES),
            (Method::Get, "/api/v1/status", COOKIES),
            (Method::Get, "/api/v1/meta", "a=b"),
        ] {
            assert!(
                Request::host(method, FLEET, path, cookies).is_err(),
                "{path}"
            );
        }
    }

    fn stream_head(wire: &[u8]) -> Head {
        let end = find(wire, b"\r\n\r\n").unwrap();
        parse_head(&wire[..end]).unwrap()
    }

    fn event(name: &str, data: &str) -> String {
        format!("event: {name}\ndata: {data}\n\n")
    }

    fn chunk(text: &str) -> String {
        format!("{:x}\r\n{text}\r\n", text.len())
    }

    #[test]
    fn an_sse_body_is_read_bytewise_into_its_events() {
        let wire = chunk(&event("hello", r#"{"version":1}"#))
            + &chunk(&event("beat", ""))
            + &chunk(&event("touched", r#"{"topics":["tasks"],"tasks":["t40"]}"#))
            + "0\r\n\r\n";
        let head = stream_head(
            b"HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nTransfer-Encoding: chunked\r\n\r\n",
        );
        let mut body = StreamBody::new(&head);
        for byte in wire.as_bytes() {
            body.feed(&[*byte]).unwrap();
        }
        assert_eq!(
            body.next_event().unwrap(),
            Some(SseEvent {
                name: "hello".to_owned(),
                data: r#"{"version":1}"#.to_owned()
            })
        );
        assert_eq!(
            body.next_event().unwrap(),
            Some(SseEvent {
                name: "beat".to_owned(),
                data: String::new()
            })
        );
        assert_eq!(
            body.next_event().unwrap(),
            Some(SseEvent {
                name: "touched".to_owned(),
                data: r#"{"topics":["tasks"],"tasks":["t40"]}"#.to_owned()
            })
        );
        assert_eq!(body.next_event().unwrap(), None);
        assert!(body.done());
    }

    #[test]
    fn an_event_split_across_chunks_and_a_crlf_delimiter_both_parse() {
        let wire = "7\r\nevent: \r\n7\r\nstatus\n\r\n1\r\n\n\r\n0\r\n\r\n";
        let head = stream_head(
            b"HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nTransfer-Encoding: chunked\r\n\r\n",
        );
        let mut body = StreamBody::new(&head);
        for piece in wire.as_bytes().chunks(3) {
            body.feed(piece).unwrap();
        }
        assert_eq!(
            body.next_event().unwrap(),
            Some(SseEvent {
                name: "status".to_owned(),
                data: String::new()
            })
        );
        let crlf =
            b"HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nContent-Length: 32\r\n\r\n";
        let head = stream_head(crlf);
        let mut body = StreamBody::new(&head);
        body.feed(b"event: status\r\ndata: {\"a\"").unwrap();
        body.feed(b":1}\r\n\r\n").unwrap();
        assert_eq!(
            body.next_event().unwrap(),
            Some(SseEvent {
                name: "status".to_owned(),
                data: r#"{"a":1}"#.to_owned()
            })
        );
    }

    #[test]
    fn a_comment_block_before_an_event_is_skipped_in_the_same_feed() {
        let head = stream_head(b"HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\n\r\n");
        let mut body = StreamBody::new(&head);
        body.feed(b": keepalive\n\nevent: status\ndata: {}\n\n")
            .unwrap();
        assert_eq!(
            body.next_event().unwrap(),
            Some(SseEvent {
                name: "status".to_owned(),
                data: "{}".to_owned()
            })
        );
        assert_eq!(body.next_event().unwrap(), None);
    }

    #[test]
    fn the_earlier_of_a_lf_and_a_crlf_terminator_ends_the_event() {
        let head = stream_head(b"HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\n\r\n");
        let mut body = StreamBody::new(&head);
        body.feed(b"event: first\r\ndata: one\r\n\r\nevent: second\ndata: two\n\n")
            .unwrap();
        assert_eq!(
            body.next_event().unwrap(),
            Some(SseEvent {
                name: "first".to_owned(),
                data: "one".to_owned()
            })
        );
        assert_eq!(
            body.next_event().unwrap(),
            Some(SseEvent {
                name: "second".to_owned(),
                data: "two".to_owned()
            })
        );
    }

    #[test]
    fn an_event_over_the_cap_or_a_broken_chunk_is_refused() {
        let head = stream_head(
            b"HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nTransfer-Encoding: chunked\r\n\r\n",
        );
        let mut body = StreamBody::new(&head);
        assert_eq!(
            body.feed(format!("{:x}\r\n", MAX_EVENT + 1).as_bytes()),
            Err(RequestError::TooLarge)
        );
        let head = stream_head(b"HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\n\r\n");
        let mut body = StreamBody::new(&head);
        let endless = format!("event: status\ndata: {}", "x".repeat(MAX_EVENT));
        body.feed(endless.as_bytes()).unwrap();
        assert_eq!(body.next_event(), Err(RequestError::TooLarge));
        let head = stream_head(
            b"HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nTransfer-Encoding: chunked\r\n\r\n",
        );
        let mut body = StreamBody::new(&head);
        assert_eq!(body.feed(b"2\r\nhiXX"), Err(RequestError::Malformed));
    }

    fn ranged(status: u16, content_range: Option<&str>, body: &[u8]) -> Response {
        Response {
            status,
            content_type: None,
            cursor: None,
            error: None,
            content_range: content_range.map(str::to_owned),
            body: body.to_vec(),
        }
    }

    #[test]
    fn a_range_request_asks_for_exactly_its_bytes() {
        let request =
            Request::range(FLEET, "/api/v1/doc/clip.mp4?raw", COOKIES, 0, 262_143).unwrap();
        assert_eq!(
            text(&request),
            "GET /f0123456789ab/api/v1/doc/clip.mp4?raw HTTP/1.1\r\nHost: localhost\r\nCookie: hand_phone_f0123456789ab=abc.def\r\nRange: bytes=0-262143\r\nConnection: close\r\n\r\n"
        );
        assert_eq!(text(&request).matches("hand_phone_").count(), 1);
        assert_eq!(request.max_body, 262_144);
        assert_eq!(request.timeout, REQUEST_TIMEOUT);
        assert!(!request.by_length);
        assert_eq!(
            Request::range(
                FLEET,
                "/api/v1/doc/clip.mp4?raw",
                "hand_phone_f999999999999=abc",
                0,
                1
            )
            .map(|_| ()),
            Err(RequestError::Unpaired)
        );
    }

    #[test]
    fn a_range_block_is_bounded_and_never_inverted() {
        let ask = |from: u64, to: u64| {
            Request::range(FLEET, "/api/v1/doc/x.mp4?raw", COOKIES, from, to).map(|_| ())
        };
        assert_eq!(ask(0, MAX_RANGE as u64 - 1), Ok(()));
        for (from, to) in [
            (5, 4),
            (0, MAX_RANGE as u64),
            (u64::MAX, u64::MAX - 1),
            (0, u64::MAX),
        ] {
            assert_eq!(ask(from, to), Err(RequestError::Malformed), "{from}-{to}");
        }
        assert_eq!(
            Request::range(FLEET, "/api/v1/../pair?raw", COOKIES, 0, 1).map(|_| ()),
            Err(RequestError::Malformed)
        );
        assert_eq!(
            Request::range(FLEET, "/api/v1/doc/x.mp4", COOKIES, 0, 1).map(|_| ()),
            Ok(())
        );
    }

    #[test]
    fn range_of_takes_only_the_block_it_asked_for() {
        let block = |status: u16, content_range: Option<&str>, body: &[u8]| {
            range_of(&ranged(status, content_range, body), 10, 13).map(|bytes| bytes.to_vec())
        };
        assert_eq!(
            block(206, Some("bytes 10-13/900"), b"abcd"),
            Ok(b"abcd".to_vec())
        );
        for (status, content_range, body) in [
            (200, Some("bytes 10-13/900"), &b"abcd"[..]),
            (416, Some("bytes */900"), b""),
            (206, Some("bytes 0-1/900"), b"abcd"),
            (206, Some("bytes 10-12/900"), b"abcd"),
            (206, Some("bytes 10-13/900"), b"abc"),
            (206, None, b"abcd"),
        ] {
            assert_eq!(
                block(status, content_range, body),
                Err(RequestError::Malformed),
                "{status} {content_range:?}"
            );
        }
        assert_eq!(
            range_of(&ranged(206, Some("bytes 13-10/900"), b"abcd"), 13, 10),
            Err(RequestError::Malformed)
        );
    }

    #[test]
    fn the_head_parser_takes_content_range_beside_the_cursor_and_the_error() {
        let wire = b"HTTP/1.1 206 Partial Content\r\nContent-Range: bytes 0-3/900\r\nX-Hand-Cursor: c7\r\nX-Hand-Error: why\r\nContent-Length: 4\r\n\r\nabcd";
        for response in [bytewise(wire, 100).unwrap(), parse(&[wire], 100).unwrap()] {
            assert_eq!(response.content_range.as_deref(), Some("bytes 0-3/900"));
            assert_eq!(response.cursor.as_deref(), Some("c7"));
            assert_eq!(response.error.as_deref(), Some("why"));
            assert_eq!(response.body, b"abcd");
        }
        let ok = parse(&[b"HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n"], 100).unwrap();
        assert_eq!(ok.content_range, None);
    }
}
