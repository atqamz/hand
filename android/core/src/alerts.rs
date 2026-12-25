use std::collections::{BTreeMap, HashMap, HashSet};
use std::fs;
use std::future::Future;
use std::io::{self, Write};
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex};
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use serde::Deserialize;
use tokio::sync::watch;
use tokio::task::{JoinHandle, JoinSet};
use tokio::time::{Instant, timeout};

use crate::backoff::Backoff;
use crate::clock::{Clock, Real};
use crate::dialer::Dialer;
use crate::dialers::{Route, fixed};
use crate::http::{Method, Request, RequestError, exchange};
use crate::open::{parse_open, valid_fleet};

pub const WAIT: Duration = Duration::from_secs(25);
pub const RESCAN: Duration = Duration::from_secs(10);
pub const POLL_HOST: Duration = Duration::from_secs(28);
const ANSWER_SLACK: Duration = Duration::from_secs(10);
const MIN_POLL: Duration = Duration::from_secs(1);
const UNREACHABLE_BACKOFF_MAX: u64 = 5 * 60;
const MAX_BODY: usize = 64 * 1024;
const MAX_ALERTS: usize = 50;
const MAX_TEXT: usize = 200;
const MAX_NAME: usize = 64;
pub(crate) const COOKIE_PREFIX: &str = "hand_phone_";

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Fleet {
    pub id: String,
    pub name: String,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Alert {
    pub seq: u64,
    pub kind: String,
    pub reference: String,
    pub text: String,
    pub link: Option<String>,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Held {
    pub host: String,
    pub fleet: String,
    pub value: String,
}

pub trait CookieSource: Sync {
    fn held(&self) -> impl Future<Output = io::Result<Vec<Held>>> + Send;

    fn cookie(&self, fleet: &str) -> impl Future<Output = io::Result<Option<String>>> + Send;
}

pub trait AlertSink: Sync {
    fn alert(&self, fleet: &Fleet, alert: &Alert) -> impl Future<Output = io::Result<()>> + Send;
    fn unpaired(&self, fleet: &str, name: Option<&str>) -> impl Future<Output = ()> + Send;
}

pub fn paired_fleets(cookie_header: &str) -> Vec<String> {
    paired_cookies(cookie_header)
        .into_iter()
        .map(|(fleet, _)| fleet)
        .collect()
}

pub(crate) fn paired_cookies(cookie_header: &str) -> Vec<(String, String)> {
    let mut fleets: Vec<(String, String)> = Vec::new();
    for pair in cookie_header.split(';') {
        let Some((name, value)) = pair.trim().split_once('=') else {
            continue;
        };
        let Some(fleet) = name.strip_prefix(COOKIE_PREFIX) else {
            continue;
        };
        if valid_fleet(fleet)
            && valid_cookie_value(value)
            && !fleets.iter().any(|(f, _)| f == fleet)
        {
            fleets.push((fleet.to_owned(), value.to_owned()));
        }
    }
    fleets
}

pub(crate) fn fleet_cookie(cookie_header: &str, fleet: &str) -> Option<String> {
    cookie_header.split(';').find_map(|pair| {
        let (name, value) = pair.trim().split_once('=')?;
        let id = name.strip_prefix(COOKIE_PREFIX)?;
        (id == fleet && valid_cookie_value(value)).then(|| format!("{name}={value}"))
    })
}

pub(crate) fn valid_cookie_value(value: &str) -> bool {
    !value.is_empty()
        && value.bytes().all(|byte| {
            (0x21..=0x7e).contains(&byte) && !matches!(byte, b'"' | b',' | b';' | b'\\')
        })
}

pub struct Feed {
    route: Route,
    dir: PathBuf,
    wait: Duration,
    clock: Arc<dyn Clock>,
    generation: Mutex<Generations>,
    nudges: watch::Sender<u64>,
    checked: Mutex<HashMap<String, u64>>,
}

#[derive(Default)]
struct Generations {
    all: u64,
    fleets: HashMap<String, u64>,
}

impl Generations {
    fn of(&self, fleet: &str) -> u64 {
        self.all + self.fleets.get(fleet).copied().unwrap_or(0)
    }
}

fn unreachable_backoff() -> Backoff {
    Backoff::capped(UNREACHABLE_BACKOFF_MAX)
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Stop {
    Forgotten,
    CookieGone,
    BoardGone,
}

enum Failure {
    CookieGone,
    BoardGone,
    Retry,
}

struct Cycle<'a> {
    fleet: &'a str,
    generation: u64,
    path: PathBuf,
    cursor: Option<u64>,
    name: Option<String>,
    refused_before: bool,
    delivered: bool,
}

enum Step {
    Stop(Stop),
    Retry,
    Next(bool),
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Once {
    Answered,
    Retry,
    Stopped(Stop),
}

impl Feed {
    pub fn new(dialer: Dialer, dir: PathBuf) -> Self {
        Self::routed(fixed(dialer), dir)
    }

    pub fn routed(route: Route, dir: PathBuf) -> Self {
        Self {
            route,
            dir,
            wait: WAIT,
            clock: Arc::new(Real),
            generation: Mutex::new(Generations::default()),
            nudges: watch::channel(0).0,
            checked: Mutex::new(HashMap::new()),
        }
    }

    pub fn nudge(&self) {
        self.nudges.send_modify(|count| *count += 1);
    }

    async fn pause(clock: &dyn Clock, backoff: &mut Backoff, nudges: &mut watch::Receiver<u64>) {
        tokio::select! {
            _ = clock.sleep_until(clock.now() + backoff.next_delay()) => {}
            _ = nudges.changed() => backoff.reset(),
        }
    }

    pub fn with_clock(mut self, clock: Arc<dyn Clock>) -> Self {
        self.clock = clock;
        self
    }

    pub fn with_wait(mut self, wait: Duration) -> Self {
        self.wait = wait;
        self
    }

    pub fn checks(&self) -> Vec<(String, u64)> {
        let mut checks: Vec<(String, u64)> = self
            .checked
            .lock()
            .unwrap()
            .iter()
            .map(|(fleet, at)| (fleet.clone(), *at))
            .collect();
        checks.sort();
        checks
    }

    fn record_check(&self, fleet: &str) {
        let at = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .map_or(0, |since| since.as_secs());
        self.checked.lock().unwrap().insert(fleet.to_owned(), at);
    }

    pub fn forget_cursor(&self, fleet: &str) {
        self.checked.lock().unwrap().remove(fleet);
        let mut generation = self.generation.lock().unwrap();
        *generation.fleets.entry(fleet.to_owned()).or_default() += 1;
        if valid_fleet(fleet) {
            let _ = fs::remove_file(self.dir.join(format!("{fleet}.cursor")));
        }
    }

    pub fn forget_cursors(&self) {
        self.checked.lock().unwrap().clear();
        let mut generation = self.generation.lock().unwrap();
        generation.all += 1;
        let Ok(entries) = fs::read_dir(&self.dir) else {
            return;
        };
        for entry in entries.flatten() {
            if entry.path().extension().is_some_and(|ext| ext == "cursor") {
                let _ = fs::remove_file(entry.path());
            }
        }
    }

    fn generation(&self, fleet: &str) -> u64 {
        self.generation.lock().unwrap().of(fleet)
    }

    fn advance(
        &self,
        fleet: &str,
        generation: u64,
        path: &Path,
        cursor: u64,
    ) -> Option<io::Result<()>> {
        let current = self.generation.lock().unwrap();
        (current.of(fleet) == generation).then(|| write_cursor(path, cursor))
    }

    pub async fn run(
        &self,
        fleet: &str,
        cookies: &impl CookieSource,
        sink: &impl AlertSink,
        refused_before: bool,
    ) -> Stop {
        let Some(mut cycle) = self.cycle(fleet, refused_before) else {
            return Stop::CookieGone;
        };
        let mut backoff = unreachable_backoff();
        let mut nudges = self.nudges.subscribe();
        let mut more = false;
        loop {
            let started = self.clock.now();
            match self.step(&mut cycle, cookies, sink, more, self.wait).await {
                Step::Stop(stop) => return stop,
                Step::Retry => Self::pause(self.clock.as_ref(), &mut backoff, &mut nudges).await,
                Step::Next(next) => {
                    backoff.reset();
                    more = next;
                    if !more {
                        self.clock.sleep_until(started + MIN_POLL).await;
                    }
                }
            }
        }
    }

    pub async fn once(
        &self,
        fleet: &str,
        cookies: &impl CookieSource,
        sink: &impl AlertSink,
        refused_before: bool,
    ) -> Once {
        let Some(mut cycle) = self.cycle(fleet, refused_before) else {
            return Once::Stopped(Stop::CookieGone);
        };
        let mut more = false;
        let mut confirming = false;
        loop {
            match self
                .step(&mut cycle, cookies, sink, more, Duration::ZERO)
                .await
            {
                Step::Stop(stop) => return Once::Stopped(stop),
                Step::Retry if confirming => return Once::Answered,
                Step::Retry => return Once::Retry,
                Step::Next(false) if !cycle.delivered => return Once::Answered,
                Step::Next(next) => {
                    more = next;
                    confirming = !next;
                }
            }
        }
    }

    fn cycle<'a>(&self, fleet: &'a str, refused_before: bool) -> Option<Cycle<'a>> {
        valid_fleet(fleet).then(|| {
            let path = self.dir.join(format!("{fleet}.cursor"));
            Cycle {
                fleet,
                generation: self.generation(fleet),
                cursor: read_cursor(&path),
                path,
                name: None,
                refused_before,
                delivered: false,
            }
        })
    }

    async fn step(
        &self,
        cycle: &mut Cycle<'_>,
        cookies: &impl CookieSource,
        sink: &impl AlertSink,
        more: bool,
        wait: Duration,
    ) -> Step {
        let answer = match self
            .poll(cycle.fleet, cookies, cycle.cursor, more, wait)
            .await
        {
            Ok(answer) => answer,
            Err(Failure::CookieGone) => {
                if self.generation(cycle.fleet) != cycle.generation {
                    return Step::Stop(Stop::Forgotten);
                }
                let _ = fs::remove_file(&cycle.path);
                sink.unpaired(cycle.fleet, cycle.name.as_deref()).await;
                return Step::Stop(Stop::CookieGone);
            }
            Err(Failure::BoardGone) => {
                if self.generation(cycle.fleet) != cycle.generation {
                    return Step::Stop(Stop::Forgotten);
                }
                if cycle.refused_before {
                    let _ = fs::remove_file(&cycle.path);
                } else {
                    sink.unpaired(cycle.fleet, cycle.name.as_deref()).await;
                }
                return Step::Stop(Stop::BoardGone);
            }
            Err(Failure::Retry) => return Step::Retry,
        };
        cycle.refused_before = false;
        cycle.name = Some(answer.fleet.name.clone());
        if self.generation(cycle.fleet) == cycle.generation {
            self.record_check(cycle.fleet);
        }
        for alert in &answer.alerts {
            if self.generation(cycle.fleet) != cycle.generation {
                return Step::Stop(Stop::Forgotten);
            }
            if sink.alert(&answer.fleet, alert).await.is_err() {
                return Step::Retry;
            }
        }
        cycle.delivered = !answer.alerts.is_empty() && cycle.cursor != Some(answer.cursor);
        if cycle.cursor != Some(answer.cursor) {
            let Some(written) =
                self.advance(cycle.fleet, cycle.generation, &cycle.path, answer.cursor)
            else {
                return Step::Stop(Stop::Forgotten);
            };
            if written.is_err() {
                return Step::Retry;
            }
            cycle.cursor = Some(answer.cursor);
        }
        Step::Next(answer.more)
    }

    async fn poll(
        &self,
        fleet: &str,
        cookies: &impl CookieSource,
        cursor: Option<u64>,
        more: bool,
        wait: Duration,
    ) -> Result<Answer, Failure> {
        let cookie = cookies
            .cookie(fleet)
            .await
            .map_err(|_| Failure::Retry)?
            .ok_or(Failure::CookieGone)?;
        let request = Request::new(
            Method::Get,
            fleet,
            &feed_path(cursor, (!more).then_some(wait)),
            Some(&cookie),
            None,
            &[],
        )
        .map_err(|error| match error {
            RequestError::Unpaired => Failure::CookieGone,
            _ => Failure::Retry,
        })?
        .within(wait + ANSWER_SLACK)
        .up_to(MAX_BODY)
        .by_length();
        let dialer = (self.route)(fleet.to_owned(), cookie.clone())
            .await
            .ok_or(Failure::Retry)?;
        let response = exchange(&dialer, &request)
            .await
            .map_err(|error| match error {
                RequestError::Unpaired => Failure::BoardGone,
                _ => Failure::Retry,
            })?;
        if response.status != 200 {
            return Err(Failure::Retry);
        }
        validate(fleet, cursor, &response.body).ok_or(Failure::Retry)
    }
}

pub struct Supervisor<C, S> {
    feed: Feed,
    cookies: C,
    sink: S,
    rescan: Duration,
    state: Mutex<State>,
}

const RETRY_SCANS: u32 = 30;

struct Running {
    task: JoinHandle<()>,
    cookie: String,
}

struct Stopped {
    cookie: String,
    retry_at: Option<Instant>,
    board_gone: bool,
}

#[derive(Default)]
struct State {
    loops: HashMap<String, Running>,
    stopped: HashMap<String, Stopped>,
    held: HashSet<String>,
    scanner: Option<JoinHandle<()>>,
}

impl<C: CookieSource + Send + 'static, S: AlertSink + Send + 'static> Supervisor<C, S> {
    pub fn new(feed: Feed, cookies: C, sink: S, rescan: Duration) -> Arc<Self> {
        Arc::new(Self {
            feed,
            cookies,
            sink,
            rescan,
            state: Mutex::new(State::default()),
        })
    }

    pub fn start(self: &Arc<Self>) {
        let mut state = self.state.lock().unwrap();
        if state
            .scanner
            .as_ref()
            .is_some_and(|task| !task.is_finished())
        {
            return;
        }
        let this = self.clone();
        state.scanner = Some(tokio::spawn(async move {
            loop {
                this.scan().await;
                let at = this.feed.clock.now() + this.rescan;
                this.feed.clock.sleep_until(at).await;
            }
        }));
    }

    pub fn pause(&self) {
        let mut state = self.state.lock().unwrap();
        if let Some(scanner) = state.scanner.take() {
            scanner.abort();
        }
        for (_, running) in state.loops.drain() {
            running.task.abort();
        }
    }

    pub fn stop(&self) {
        self.pause();
        self.state.lock().unwrap().stopped.clear();
    }

    pub fn nudge(&self) {
        self.feed.nudge();
    }

    pub fn checks(&self) -> Vec<(String, u64)> {
        self.feed.checks()
    }

    pub fn forget_all(&self) {
        let mut state = self.state.lock().unwrap();
        let ended: Vec<(String, Running)> = state.loops.drain().collect();
        for (fleet, running) in ended {
            running.task.abort();
            state.stopped.insert(
                fleet,
                Stopped {
                    cookie: running.cookie,
                    retry_at: None,
                    board_gone: false,
                },
            );
        }
        self.feed.forget_cursors();
    }

    pub fn hold(&self, fleets: &[String]) {
        let mut state = self.state.lock().unwrap();
        for fleet in fleets {
            if let Some(running) = state.loops.remove(fleet) {
                running.task.abort();
            }
            state.held.insert(fleet.clone());
        }
    }

    pub fn unhold(&self, fleets: &[String]) -> bool {
        let mut state = self.state.lock().unwrap();
        for fleet in fleets {
            state.held.remove(fleet);
        }
        state.scanner.is_some()
    }

    pub async fn release(self: &Arc<Self>, fleets: &[String]) {
        if self.unhold(fleets) {
            self.scan().await;
        }
    }

    pub fn forget_fleets(&self, fleets: &[String]) {
        let mut state = self.state.lock().unwrap();
        for fleet in fleets {
            if let Some(running) = state.loops.remove(fleet) {
                running.task.abort();
                state.stopped.insert(
                    fleet.clone(),
                    Stopped {
                        cookie: running.cookie,
                        retry_at: None,
                        board_gone: false,
                    },
                );
            }
            self.feed.forget_cursor(fleet);
        }
    }

    pub async fn scan(self: &Arc<Self>) {
        let present = match self.cookies.held().await {
            Ok(held) => held,
            Err(_) => return,
        };
        let now = self.feed.clock.now();
        let mut state = self.state.lock().unwrap();
        state
            .stopped
            .retain(|fleet, _| present.iter().any(|held| held.fleet == *fleet));
        for Held {
            fleet,
            value: cookie,
            ..
        } in present
        {
            if state.held.contains(&fleet) {
                continue;
            }
            if let Some(running) = state.loops.get_mut(&fleet)
                && !running.task.is_finished()
            {
                running.cookie = cookie;
                continue;
            }
            let stopped = state.stopped.get(&fleet);
            if let Some(stopped) = stopped
                && stopped.cookie == cookie
                && stopped.retry_at.is_none_or(|at| now < at)
            {
                continue;
            }
            let refused_before = stopped.is_some_and(|s| s.cookie == cookie && s.board_gone);
            let this = self.clone();
            let id = fleet.clone();
            let task = tokio::spawn(async move {
                let stop = this
                    .feed
                    .run(&id, &this.cookies, &this.sink, refused_before)
                    .await;
                if stop == Stop::Forgotten {
                    return;
                }
                let mut state = this.state.lock().unwrap();
                let Some(running) = state.loops.get(&id) else {
                    return;
                };
                let cookie = running.cookie.clone();
                state.stopped.insert(
                    id,
                    Stopped {
                        cookie,
                        retry_at: Some(this.feed.clock.now() + this.rescan * RETRY_SCANS),
                        board_gone: stop == Stop::BoardGone,
                    },
                );
            });
            state.stopped.remove(&fleet);
            state.loops.insert(fleet, Running { task, cookie });
        }
    }

    pub async fn poll_once(self: &Arc<Self>, within: Duration) -> bool {
        let present = match self.cookies.held().await {
            Ok(held) => held,
            Err(_) => return false,
        };
        let mut due: BTreeMap<String, Vec<(String, String, bool)>> = BTreeMap::new();
        {
            let mut state = self.state.lock().unwrap();
            state
                .stopped
                .retain(|fleet, _| present.iter().any(|held| held.fleet == *fleet));
            for Held {
                host,
                fleet,
                value: cookie,
            } in present
            {
                if state.held.contains(&fleet) {
                    continue;
                }
                let stopped = state.stopped.get(&fleet);
                if let Some(stopped) = stopped
                    && stopped.cookie == cookie
                    && stopped.retry_at.is_none()
                {
                    continue;
                }
                let refused_before = stopped.is_some_and(|s| s.cookie == cookie && s.board_gone);
                due.entry(host)
                    .or_default()
                    .push((fleet, cookie, refused_before));
            }
        }
        if due.is_empty() {
            return true;
        }
        let reached = Arc::new(AtomicBool::new(false));
        let mut hosts = JoinSet::new();
        for fleets in due.into_values() {
            let (this, reached) = (self.clone(), reached.clone());
            hosts.spawn(async move {
                let _ = timeout(within, this.poll_host(fleets, &reached)).await;
            });
        }
        while hosts.join_next().await.is_some() {}
        reached.load(Ordering::SeqCst)
    }

    async fn poll_host(&self, fleets: Vec<(String, String, bool)>, reached: &AtomicBool) {
        for (fleet, cookie, refused_before) in fleets {
            let once = self
                .feed
                .once(&fleet, &self.cookies, &self.sink, refused_before)
                .await;
            if once != Once::Retry {
                reached.store(true, Ordering::SeqCst);
            }
            let mut state = self.state.lock().unwrap();
            match once {
                Once::Stopped(Stop::Forgotten) | Once::Retry => {}
                Once::Stopped(stop) => {
                    state.stopped.insert(
                        fleet,
                        Stopped {
                            cookie,
                            retry_at: Some(self.feed.clock.now() + self.rescan * RETRY_SCANS),
                            board_gone: stop == Stop::BoardGone,
                        },
                    );
                }
                Once::Answered => {
                    state.stopped.remove(&fleet);
                }
            }
        }
    }
}

fn feed_path(cursor: Option<u64>, wait: Option<Duration>) -> String {
    let mut query = Vec::new();
    if let Some(cursor) = cursor {
        query.push(format!("after={cursor}"));
    }
    if let Some(wait) = wait {
        query.push(format!("wait={}", wait.as_secs()));
    }
    format!("/alerts/feed?{}", query.join("&"))
}

#[derive(Deserialize)]
struct WireAnswer {
    version: u64,
    fleet: WireFleet,
    cursor: u64,
    more: bool,
    alerts: Vec<WireAlert>,
}

#[derive(Deserialize)]
struct WireFleet {
    id: String,
    name: String,
}

#[derive(Deserialize)]
struct WireAlert {
    seq: u64,
    kind: String,
    r#ref: String,
    text: String,
    link: String,
}

struct Answer {
    fleet: Fleet,
    alerts: Vec<Alert>,
    cursor: u64,
    more: bool,
}

fn validate(fleet: &str, after: Option<u64>, body: &[u8]) -> Option<Answer> {
    let wire: WireAnswer = serde_json::from_slice(body).ok()?;
    if wire.version != 1 || wire.fleet.id != fleet || wire.alerts.len() > MAX_ALERTS {
        return None;
    }
    match wire.alerts.last() {
        Some(last) => {
            let mut floor = after?;
            for alert in &wire.alerts {
                if alert.seq <= floor {
                    return None;
                }
                floor = alert.seq;
            }
            if wire.cursor != last.seq {
                return None;
            }
        }
        None => {
            if after.is_some_and(|after| wire.cursor > after) {
                return None;
            }
        }
    }
    let more = wire.more && !wire.alerts.is_empty();
    let alerts = wire
        .alerts
        .into_iter()
        .filter_map(|alert| {
            let text = clean(&alert.text, MAX_TEXT);
            (!text.trim().is_empty()).then(|| Alert {
                seq: alert.seq,
                kind: clean(&alert.kind, MAX_NAME),
                reference: clean(&alert.r#ref, MAX_NAME),
                text,
                link: Some(alert.link)
                    .filter(|link| parse_open(link).is_some_and(|open| open.fleet == fleet)),
            })
        })
        .collect::<Vec<_>>();
    Some(Answer {
        more,
        cursor: wire.cursor,
        fleet: Fleet {
            id: fleet.to_owned(),
            name: clean(&wire.fleet.name, MAX_NAME),
        },
        alerts,
    })
}

pub(crate) fn clean(text: &str, max: usize) -> String {
    text.chars()
        .filter_map(|c| match c {
            c if c.is_control() || matches!(c, '\u{2028}' | '\u{2029}') => Some(' '),
            c if is_format(c) => None,
            c => Some(c),
        })
        .take(max)
        .collect()
}

fn is_format(c: char) -> bool {
    matches!(c,
        '\u{AD}'
        | '\u{600}'..='\u{605}'
        | '\u{61C}'
        | '\u{6DD}'
        | '\u{70F}'
        | '\u{890}'..='\u{891}'
        | '\u{8E2}'
        | '\u{180E}'
        | '\u{200B}'..='\u{200F}'
        | '\u{202A}'..='\u{202E}'
        | '\u{2060}'..='\u{2064}'
        | '\u{2066}'..='\u{206F}'
        | '\u{FEFF}'
        | '\u{FFF9}'..='\u{FFFB}'
        | '\u{110BD}'
        | '\u{110CD}'
        | '\u{13430}'..='\u{1343F}'
        | '\u{1BCA0}'..='\u{1BCA3}'
        | '\u{1D173}'..='\u{1D17A}'
        | '\u{E0001}'
        | '\u{E0020}'..='\u{E007F}')
}

fn read_cursor(path: &Path) -> Option<u64> {
    fs::read_to_string(path).ok()?.trim().parse().ok()
}

fn write_cursor(path: &Path, cursor: u64) -> io::Result<()> {
    if let Some(dir) = path.parent() {
        fs::create_dir_all(dir)?;
    }
    let temp = path.with_extension("cursor.tmp");
    let mut file = fs::File::create(&temp)?;
    file.write_all(cursor.to_string().as_bytes())?;
    file.sync_all()?;
    fs::rename(&temp, path)
}

#[cfg(test)]
mod tests {
    use serde_json::{Value, json};

    use tokio::time::timeout;

    use super::*;
    use crate::testutil::TempDir;

    const FLEET: &str = "f0123456789ab";

    fn body(cursor: u64, alerts: Vec<Value>) -> Vec<u8> {
        json!({"version": 1, "fleet": {"id": FLEET, "name": "hand"}, "cursor": cursor, "more": false, "alerts": alerts})
            .to_string()
            .into_bytes()
    }

    fn alert(seq: u64) -> Value {
        json!({"seq": seq, "at": "2026-11-10T03:12:00Z", "kind": "attempt.failed", "ref": "a1", "text": "a1 failed", "link": ""})
    }

    #[test]
    fn forgetting_one_fleets_cursor_leaves_every_other_fleets_generation_alone() {
        let nowhere: Route = Arc::new(|_, _| Box::pin(async { None }));
        let dir = TempDir::new();
        let feed = Feed::routed(nowhere, dir.path().to_owned());
        let before = (
            feed.generation("f0123456789ab"),
            feed.generation("f999999999999"),
        );

        feed.forget_cursor("f0123456789ab");

        assert_ne!(feed.generation("f0123456789ab"), before.0);
        assert_eq!(feed.generation("f999999999999"), before.1);
        feed.forget_cursors();
        assert_ne!(feed.generation("f999999999999"), before.1);
    }

    #[test]
    fn the_unreachable_backoff_doubles_to_five_minutes_and_stays_there() {
        let mut backoff = unreachable_backoff();
        let bases = [1, 2, 4, 8, 16, 32, 64, 128, 256, 300, 300, 300, 300];
        for base in bases {
            let delay = backoff.next_delay();
            assert!(delay >= Duration::from_secs(base), "{delay:?} < {base}");
            assert!(
                delay <= Duration::from_secs_f64(base as f64 * 1.25),
                "{delay:?} > {base}"
            );
        }
        backoff.reset();
        assert!(backoff.next_delay() <= Duration::from_millis(1250));
    }

    #[tokio::test]
    async fn a_nudge_during_the_wait_ends_it_and_starts_the_backoff_again() {
        let feed = Feed::new(
            Dialer::new(
                iroh::Endpoint::builder(iroh::endpoint::presets::Minimal)
                    .bind()
                    .await
                    .unwrap(),
                None,
            ),
            PathBuf::new(),
        );
        let mut backoff = unreachable_backoff();
        for _ in 0..8 {
            backoff.next_delay();
        }
        let mut nudges = feed.nudges.subscribe();
        let waiting = tokio::spawn(async move {
            Feed::pause(&Real, &mut backoff, &mut nudges).await;
            backoff
        });
        tokio::time::sleep(Duration::from_millis(100)).await;
        assert!(
            !waiting.is_finished(),
            "the wait of minutes ended by itself"
        );
        feed.nudge();
        let mut backoff = timeout(Duration::from_secs(1), waiting)
            .await
            .expect("the nudge ends a wait of minutes")
            .unwrap();
        assert!(backoff.next_delay() <= Duration::from_millis(1250));
    }

    #[test]
    fn the_cookie_header_yields_the_fleets_and_only_the_fleets_cookie() {
        let header = "a=b; hand_phone_f0123456789ab=abc; hand_phone_f999999999999=def; hand_phone_f0123456789ab=abc; hand_phone_bad=1; hand_phone_f0123456789ac=; hand_phone_f0123456789ad=a\"b";
        assert_eq!(paired_fleets(header), ["f0123456789ab", "f999999999999"]);
        assert_eq!(
            fleet_cookie(header, FLEET).as_deref(),
            Some("hand_phone_f0123456789ab=abc")
        );
        assert_eq!(fleet_cookie(header, "f0123456789ad"), None);
        assert_eq!(fleet_cookie("a=b", FLEET), None);
    }

    #[test]
    fn the_feed_path_carries_the_cursor_and_the_wait() {
        assert_eq!(
            feed_path(Some(7), Some(WAIT)),
            "/alerts/feed?after=7&wait=25"
        );
        assert_eq!(feed_path(None, None), "/alerts/feed?");
    }

    #[test]
    fn a_valid_answer_is_cleaned_and_its_links_checked_against_the_fleet() {
        let mut first = alert(8);
        first["text"] = json!(format!("a\nb\u{7}{}", "z".repeat(300)));
        first["link"] = json!("handboard://open/f0123456789ab/attempt/a1");
        let mut second = alert(9);
        second["link"] = json!("handboard://open/f999999999999/attempt/a1");
        let mut third = alert(10);
        third["link"] = json!("handboard://c#v1.x");
        let answer = validate(FLEET, Some(7), &body(10, vec![first, second, third])).unwrap();
        assert_eq!(answer.cursor, 10);
        assert_eq!(answer.alerts[0].text.chars().count(), 200);
        assert!(answer.alerts[0].text.starts_with("a b "));
        assert_eq!(
            answer.alerts[0].link.as_deref(),
            Some("handboard://open/f0123456789ab/attempt/a1")
        );
        assert_eq!(answer.alerts[1].link, None);
        assert_eq!(answer.alerts[2].link, None);
    }

    #[test]
    fn an_answer_that_breaks_the_contract_is_refused() {
        let wrong_version = json!({"version": 2, "fleet": {"id": FLEET, "name": "h"}, "cursor": 0, "more": false, "alerts": []});
        let other_fleet = json!({"version": 1, "fleet": {"id": "f999999999999", "name": "h"}, "cursor": 0, "more": false, "alerts": []});
        let missing =
            json!({"version": 1, "fleet": {"id": FLEET, "name": "h"}, "cursor": 0, "alerts": []});
        let many: Vec<Value> = (8..=58).map(alert).collect();
        let cases: Vec<(&str, Option<u64>, Vec<u8>)> = vec![
            ("not json", Some(7), b"<html>".to_vec()),
            ("empty", Some(7), Vec::new()),
            ("version", Some(7), wrong_version.to_string().into_bytes()),
            ("fleet", Some(7), other_fleet.to_string().into_bytes()),
            ("missing field", Some(7), missing.to_string().into_bytes()),
            ("51 alerts", Some(7), body(58, many)),
            ("replay on first poll", None, body(8, vec![alert(8)])),
            ("seq not after", Some(8), body(8, vec![alert(8)])),
            ("seq descending", Some(7), body(9, vec![alert(9), alert(8)])),
            ("empty answer above after", Some(7), body(999, vec![])),
            (
                "cursor is not the last seq",
                Some(7),
                body(12, vec![alert(8)]),
            ),
            (
                "negative seq",
                Some(7),
                body(
                    8,
                    vec![json!({"seq": -1, "kind": "k", "ref": "r", "text": "t", "link": ""})],
                ),
            ),
        ];
        for (name, after, bytes) in cases {
            assert!(validate(FLEET, after, &bytes).is_none(), "{name}");
        }
    }

    #[test]
    fn format_and_separator_characters_are_dropped_and_a_blank_alert_is_skipped() {
        let mut spoof = alert(8);
        spoof["text"] = json!("a\u{202e}b\u{200b}c\u{2028}d\u{2069}e\u{feff}");
        let mut blank = alert(9);
        blank["text"] = json!(" \u{202e}\u{2028}\u{a0}\u{200b}\t");
        let answer = validate(FLEET, Some(7), &body(9, vec![spoof, blank])).unwrap();
        assert_eq!(answer.cursor, 9);
        assert_eq!(answer.alerts.len(), 1);
        assert_eq!(answer.alerts[0].text, "abc de");
        let mut all_blank = alert(8);
        all_blank["text"] = json!("\u{200b}");
        let mut skipped = json!({"version": 1, "fleet": {"id": FLEET, "name": "h"}, "cursor": 8, "more": true, "alerts": [all_blank]});
        skipped["more"] = json!(true);
        let answer = validate(FLEET, Some(7), skipped.to_string().as_bytes()).unwrap();
        assert!(answer.alerts.is_empty() && answer.more && answer.cursor == 8);
    }

    #[test]
    fn a_cursor_that_fell_behind_restarts_and_more_needs_alerts() {
        let reset = validate(FLEET, Some(40), &body(3, vec![])).unwrap();
        assert_eq!((reset.cursor, reset.alerts.len()), (3, 0));
        let mut spin = json!({"version": 1, "fleet": {"id": FLEET, "name": "h"}, "cursor": 3, "more": true, "alerts": []});
        assert!(
            !validate(FLEET, Some(3), spin.to_string().as_bytes())
                .unwrap()
                .more
        );
        spin["alerts"] = json!([alert(4)]);
        spin["cursor"] = json!(4);
        assert!(
            validate(FLEET, Some(3), spin.to_string().as_bytes())
                .unwrap()
                .more
        );
    }

    #[test]
    fn the_cursor_is_written_by_rename_and_a_bad_file_is_no_cursor() {
        let dir = TempDir::new();
        let path = dir.path().join("alerts").join("f0123456789ab.cursor");
        assert_eq!(read_cursor(&path), None);
        write_cursor(&path, 41).unwrap();
        write_cursor(&path, 42).unwrap();
        assert_eq!(read_cursor(&path), Some(42));
        assert_eq!(fs::read_dir(path.parent().unwrap()).unwrap().count(), 1);
        for bad in ["", "abc", "-1", "1 2"] {
            fs::write(&path, bad).unwrap();
            assert_eq!(read_cursor(&path), None, "{bad:?}");
        }
    }

    #[test]
    fn the_contracts_numbers_and_exchanges_hold() {
        let vectors: Value =
            serde_json::from_str(include_str!("../../../docs/companion-vectors.json")).unwrap();
        let alerts = &vectors["alerts"];
        assert_eq!(alerts["wait_seconds_max"], WAIT.as_secs());
        assert_eq!(alerts["batch_max"], MAX_ALERTS);
        assert_eq!(alerts["text_max_runes"], MAX_TEXT);
        let exchanges = alerts["exchanges"].as_array().unwrap();
        assert!(!exchanges.is_empty());
        for exchange in exchanges {
            let after = exchange["request"]
                .as_str()
                .unwrap()
                .trim_start_matches('?')
                .split('&')
                .find_map(|pair| pair.strip_prefix("after=")?.parse().ok());
            let answer = validate(FLEET, after, exchange["body"].to_string().as_bytes())
                .unwrap_or_else(|| panic!("{}", exchange["name"]));
            let expected = exchange["body"]["alerts"].as_array().unwrap();
            assert_eq!(answer.alerts.len(), expected.len(), "{}", exchange["name"]);
            for (got, want) in answer.alerts.iter().zip(expected) {
                assert_eq!(
                    got.link.as_deref(),
                    want["link"].as_str(),
                    "{}",
                    exchange["name"]
                );
                assert_eq!(got.text, want["text"].as_str().unwrap());
            }
        }
    }
}
