use std::io;
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

use tokio::sync::{Notify, watch};
use tokio::time::sleep;

use crate::alerts::CookieSource;
use crate::backoff::Backoff;
use crate::dialer::{BACKOFF_RESET, Dialer};
use crate::dialers::{Route, fixed};
use crate::http::{Method, Request, RequestError, SseStream};

pub const WATCHDOG: Duration = Duration::from_secs(35);
const EVENTS: &str = "/api/v1/events";

#[derive(Clone, Default)]
pub struct Cancel(Arc<CancelInner>);

#[derive(Default)]
struct CancelInner {
    cancelled: AtomicBool,
    notify: Notify,
}

impl Cancel {
    pub fn cancel(&self) {
        self.0.cancelled.store(true, Ordering::SeqCst);
        self.0.notify.notify_one();
    }

    pub fn is_cancelled(&self) -> bool {
        self.0.cancelled.load(Ordering::SeqCst)
    }

    pub async fn cancelled(&self) {
        if self.is_cancelled() {
            return;
        }
        self.0.notify.notified().await;
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum LiveEnd {
    Stopped,
    Unpaired,
}

pub trait LiveSink: Sync {
    fn live(&self, fleet: &str, topic: &str, json: &str) -> io::Result<()>;

    fn link(&self, fleet: &str, state: &str, since: u64) -> io::Result<()>;
}

#[derive(Clone)]
pub struct Live {
    route: Route,
    watchdog: Duration,
    changes: Option<watch::Receiver<u64>>,
}

enum Attempt {
    Stopped,
    Unpaired,
    Lost,
}

impl Live {
    pub fn new(dialer: Dialer) -> Self {
        Self::routed(fixed(dialer))
    }

    pub fn routed(route: Route) -> Self {
        Self {
            route,
            watchdog: WATCHDOG,
            changes: None,
        }
    }

    pub fn with_watchdog(mut self, watchdog: Duration) -> Self {
        self.watchdog = watchdog;
        self
    }

    pub fn woken_by(mut self, changes: watch::Receiver<u64>) -> Self {
        self.changes = Some(changes);
        self
    }

    pub async fn run(
        &self,
        fleet: &str,
        cookies: &impl CookieSource,
        sink: &impl LiveSink,
        cancel: &Cancel,
    ) -> LiveEnd {
        let mut healthy = now_millis();
        let end = self
            .run_streams(fleet, cookies, sink, cancel, &mut healthy)
            .await;
        let _ = sink.link(
            fleet,
            match end {
                LiveEnd::Stopped => "stopped",
                LiveEnd::Unpaired => "unpaired",
            },
            healthy,
        );
        end
    }

    async fn run_streams(
        &self,
        fleet: &str,
        cookies: &impl CookieSource,
        sink: &impl LiveSink,
        cancel: &Cancel,
        healthy: &mut u64,
    ) -> LiveEnd {
        let mut backoff = Backoff::default();
        let mut changes = self.changes.clone();
        loop {
            if cancel.is_cancelled() {
                return LiveEnd::Stopped;
            }
            let started = Instant::now();
            match self.attempt(fleet, cookies, sink, cancel, healthy).await {
                Ok(()) | Err(Attempt::Stopped) => return LiveEnd::Stopped,
                Err(Attempt::Unpaired) => return LiveEnd::Unpaired,
                Err(Attempt::Lost) => {
                    if started.elapsed() >= BACKOFF_RESET {
                        backoff.reset();
                    }
                    if sink.link(fleet, "reconnecting", *healthy).is_err() {
                        return LiveEnd::Stopped;
                    }
                    tokio::select! {
                        _ = sleep(backoff.next_delay()) => {}
                        _ = changed(&mut changes) => backoff.reset(),
                        _ = cancel.cancelled() => return LiveEnd::Stopped,
                    }
                }
            }
        }
    }

    async fn attempt(
        &self,
        fleet: &str,
        cookies: &impl CookieSource,
        sink: &impl LiveSink,
        cancel: &Cancel,
        healthy: &mut u64,
    ) -> Result<(), Attempt> {
        let cookie = match cookies.cookie(fleet).await {
            Ok(Some(cookie)) => cookie,
            Ok(None) => return Err(Attempt::Unpaired),
            Err(_) => return Err(Attempt::Lost),
        };
        let request = Request::new(Method::Get, fleet, EVENTS, Some(&cookie), None, &[]).map_err(
            |error| match error {
                RequestError::Unpaired => Attempt::Unpaired,
                _ => Attempt::Lost,
            },
        )?;
        let routed = tokio::select! {
            routed = (self.route)(fleet.to_owned(), cookie.clone()) => routed,
            _ = cancel.cancelled() => return Err(Attempt::Stopped),
        };
        let Some(dialer) = routed else {
            return Err(Attempt::Lost);
        };
        let mut stream = tokio::select! {
            result = SseStream::open(&dialer, &request, self.watchdog) => {
                result.map_err(failure)?
            }
            _ = cancel.cancelled() => return Err(Attempt::Stopped),
        };
        if cancel.is_cancelled() {
            return Err(Attempt::Stopped);
        }
        if sink.link(fleet, "live", 0).is_err() {
            return Err(Attempt::Stopped);
        }
        loop {
            tokio::select! {
                _ = cancel.cancelled() => return Err(Attempt::Stopped),
                event = stream.next(self.watchdog) => match event {
                    Ok(event) => {
                        *healthy = now_millis();
                        if sink.live(fleet, &event.name, &event.data).is_err() {
                            return Err(Attempt::Stopped);
                        }
                    }
                    Err(error) => return Err(failure(error)),
                },
            }
        }
    }
}

async fn changed(changes: &mut Option<watch::Receiver<u64>>) {
    if let Some(changes) = changes
        && changes.changed().await.is_ok()
    {
        return;
    }
    std::future::pending().await
}

fn failure(error: RequestError) -> Attempt {
    match error {
        RequestError::Unpaired => Attempt::Unpaired,
        _ => Attempt::Lost,
    }
}

fn now_millis() -> u64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|elapsed| elapsed.as_millis() as u64)
        .unwrap_or(0)
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::alerts::Held;
    use tokio::sync::mpsc;
    use tokio::time::Instant as Clock;

    struct Paired;

    impl CookieSource for Paired {
        async fn held(&self) -> io::Result<Vec<Held>> {
            Ok(Vec::new())
        }

        async fn cookie(&self, _fleet: &str) -> io::Result<Option<String>> {
            Ok(Some("hand_phone_f000000000003=abc123".to_owned()))
        }
    }

    struct Links(mpsc::UnboundedSender<String>);

    impl LiveSink for Links {
        fn live(&self, _fleet: &str, _topic: &str, _json: &str) -> io::Result<()> {
            Ok(())
        }

        fn link(&self, _fleet: &str, state: &str, _since: u64) -> io::Result<()> {
            let _ = self.0.send(state.to_owned());
            Ok(())
        }
    }

    #[tokio::test(start_paused = true)]
    async fn a_network_change_ends_the_wait_before_the_next_reconnect() {
        let (changes, seen) = watch::channel(0_u64);
        let (sent, mut links) = mpsc::unbounded_channel();
        let cancel = Cancel::default();
        let stop = cancel.clone();
        let live = Live::routed(Arc::new(|_, _| Box::pin(std::future::ready(None)))).woken_by(seen);
        let run = tokio::spawn(async move {
            live.run("f000000000003", &Paired, &Links(sent), &stop)
                .await
        });
        for _ in 0..5 {
            assert_eq!(links.recv().await.as_deref(), Some("reconnecting"));
        }

        let changed = Clock::now();
        changes.send_modify(|count| *count += 1);
        assert_eq!(links.recv().await.as_deref(), Some("reconnecting"));
        assert!(changed.elapsed() < Duration::from_millis(100));

        let again = Clock::now();
        assert_eq!(links.recv().await.as_deref(), Some("reconnecting"));
        assert!(again.elapsed() < Duration::from_secs(2));

        cancel.cancel();
        assert_eq!(run.await.unwrap(), LiveEnd::Stopped);
    }
}
