use std::collections::HashSet;
use std::fmt;
use std::future::Future;
use std::io;
use std::path::PathBuf;
use std::sync::Arc;
use std::sync::Mutex as StdMutex;
use std::sync::atomic::{AtomicBool, AtomicU64, Ordering};
use std::time::Duration;

use iroh::SecretKey;
use iroh::address_lookup::{DnsAddressLookup, PkarrResolver};
use iroh::endpoint::{Builder, Endpoint, PortmapperConfig, QuicTransportConfig, VarInt, presets};
use tokio::sync::watch;
use tokio::task::JoinHandle;
use tokio::time::timeout;

use crate::alerts::{AlertSink, CookieSource, Supervisor};
use crate::dialer::{ALPN, Dialer, STREAMS_PER_CONNECTION, parse_target};
use crate::dialers::Dialers;
use crate::http::{Request, RequestError, Response, exchange};
use crate::key::{self, KeyCipher};
use crate::link::{Link, short_id};
use crate::pair::{PairError, redeem};
use crate::pairing::{Offer, OfferError, Pairing};
use crate::sessions::{Paired, Refusal, Sessions};
use crate::signout::{Fate, Left, SignOut, sign_out_fleet};
#[cfg(test)]
use crate::testutil::Switch;

pub const POLL_DEADLINE: Duration = Duration::from_secs(30);
const BIND_LIMIT: Duration = Duration::from_secs(20);
const CLOSE_LIMIT: Duration = Duration::from_secs(5);

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Polled {
    Live,
    Reached,
    Missed,
}

fn builder(transport: QuicTransportConfig) -> Builder {
    Endpoint::builder(presets::N0)
        .clear_address_lookup()
        .address_lookup(PkarrResolver::n0_dns())
        .address_lookup(DnsAddressLookup::n0_dns())
        .portmapper_config(PortmapperConfig::Disabled)
        .alpns(vec![ALPN.to_vec()])
        .transport_config(transport)
}

struct Binding {
    secret_key: SecretKey,
    transport: QuicTransportConfig,
    #[cfg(test)]
    binds: Switch,
}

impl Binding {
    async fn bind(&self) -> Result<Endpoint, StartError> {
        #[cfg(test)]
        self.binds.pass().await;
        builder(self.transport.clone())
            .secret_key(self.secret_key.clone())
            .bind()
            .await
            .map_err(|error| StartError::Bind(error.to_string()))
    }
}

#[derive(Default)]
struct Duty {
    power: tokio::sync::Mutex<()>,
    asleep: AtomicBool,
    sleeps: AtomicU64,
    wakes: AtomicU64,
    polls: AtomicU64,
}

pub struct CompanionConfig {
    pub data_dir: PathBuf,
    pub cipher: Arc<dyn KeyCipher>,
}

#[derive(Clone)]
pub struct Companion {
    dialers: Dialers,
    pairing: std::sync::Arc<StdMutex<Pairing>>,
    store: std::sync::Arc<StdMutex<()>>,
    network_changes: watch::Sender<u64>,
    binding: Arc<Binding>,
    duty: Arc<Duty>,
    #[cfg(test)]
    gate: std::sync::Arc<StdMutex<Option<std::sync::Arc<Gate>>>>,
}

#[cfg(test)]
struct Gate {
    reached: tokio::sync::Notify,
    resume: tokio::sync::Notify,
}

struct Holding<'a, C: CookieSource + Send + 'static, S: AlertSink + Send + 'static> {
    supervisor: &'a Supervisor<C, S>,
    fleets: Vec<String>,
}

impl<C: CookieSource + Send + 'static, S: AlertSink + Send + 'static> Holding<'_, C, S> {
    fn add(&mut self, fleets: &[String]) {
        self.supervisor.hold(fleets);
        self.fleets.extend_from_slice(fleets);
    }

    fn take(&mut self) -> Vec<String> {
        std::mem::take(&mut self.fleets)
    }
}

impl<C: CookieSource + Send + 'static, S: AlertSink + Send + 'static> Drop for Holding<'_, C, S> {
    fn drop(&mut self) {
        self.supervisor.unhold(&self.fleets);
    }
}

impl Companion {
    pub fn dialers(&self) -> &Dialers {
        &self.dialers
    }

    pub async fn start(config: CompanionConfig) -> Result<Self, StartError> {
        std::fs::create_dir_all(&config.data_dir)?;
        let secret_key = key::load_or_create(&config.data_dir, config.cipher.as_ref())?;
        let transport = QuicTransportConfig::builder()
            .max_concurrent_bidi_streams(VarInt::from_u32(STREAMS_PER_CONNECTION as u32))
            .max_concurrent_uni_streams(VarInt::from_u32(0))
            .build();
        let binding = Arc::new(Binding {
            secret_key,
            transport,
            #[cfg(test)]
            binds: Switch::default(),
        });
        let endpoint = binding.bind().await?;
        Ok(Self {
            dialers: Dialers::new(endpoint),
            pairing: std::sync::Arc::new(StdMutex::new(Pairing::default())),
            store: std::sync::Arc::new(StdMutex::new(())),
            network_changes: watch::Sender::new(0),
            binding,
            duty: Arc::new(Duty::default()),
            #[cfg(test)]
            gate: std::sync::Arc::new(StdMutex::new(None)),
        })
    }

    pub async fn route(&self, sessions: &Sessions, fleet: &str, cookie: &str) -> Option<Dialer> {
        let (endpoint, relay) = sessions.route_of(fleet, cookie)?;
        let target = parse_target(&endpoint, relay.as_deref()).ok()?;
        let dialer = self.dialers.host(&endpoint, target).await;
        if !sessions
            .hosts()
            .iter()
            .any(|host| host.endpoint == endpoint)
        {
            self.dialers.remove(&endpoint).await;
            return None;
        }
        Some(dialer)
    }

    pub async fn request(
        &self,
        sessions: &Sessions,
        fleet: &str,
        cookie: &str,
        request: &Request,
    ) -> Result<Response, RequestError> {
        let dialer = self
            .route(sessions, fleet, cookie)
            .await
            .ok_or(RequestError::NoHost)?;
        exchange(&dialer, request).await
    }

    pub fn phone_id(&self) -> String {
        short_id(&self.dialers.endpoint().id().to_string())
    }

    pub fn offer_link(&self, sessions: &Sessions, text: &str) -> Result<Offer, OfferError> {
        self.pairing
            .lock()
            .unwrap()
            .offer(text.trim(), |endpoint, claim| {
                sessions.name_clashes(endpoint, claim)
            })
    }

    pub fn pending_offer(&self, sessions: &Sessions) -> Option<Offer> {
        self.pairing
            .lock()
            .unwrap()
            .pending_offer(|endpoint, claim| sessions.name_clashes(endpoint, claim))
    }

    pub fn cancel_pairing(&self) {
        self.pairing.lock().unwrap().clear_pending();
    }

    pub async fn forget_all(&self, clear: impl FnOnce() -> io::Result<()>) -> io::Result<()> {
        let cleared = {
            let _store = self.store.lock().unwrap();
            let cleared = clear();
            self.pairing.lock().unwrap().forget();
            cleared
        };
        self.dialers.clear().await;
        cleared
    }

    pub async fn forget_host(
        &self,
        endpoint: &str,
        clear: impl FnOnce() -> io::Result<()>,
    ) -> io::Result<()> {
        self.forget_host_when(endpoint, || true, clear)
            .await
            .map(|_| ())
    }

    async fn forget_host_when(
        &self,
        endpoint: &str,
        still: impl FnOnce() -> bool,
        clear: impl FnOnce() -> io::Result<()>,
    ) -> io::Result<bool> {
        let cleared = {
            let _store = self.store.lock().unwrap();
            if !still() {
                return Ok(false);
            }
            let cleared = clear();
            self.pairing.lock().unwrap().forget_host(endpoint);
            cleared
        };
        self.dialers.remove(endpoint).await;
        cleared.map(|()| true)
    }

    pub async fn sign_out_host<C, S>(
        &self,
        sessions: &Sessions,
        supervisor: &Arc<Supervisor<C, S>>,
        endpoint: &str,
        clear: impl FnOnce() -> io::Result<()>,
    ) -> io::Result<SignOut>
    where
        C: CookieSource + Send + 'static,
        S: AlertSink + Send + 'static,
    {
        let mut clear = Some(clear);
        let mut holding = Holding {
            supervisor,
            fleets: Vec::new(),
        };
        let mut attempted: HashSet<String> = HashSet::new();
        let mut left = Vec::new();
        let mut down = false;
        let mut done = false;
        loop {
            let fresh: Vec<_> = sessions
                .hosts()
                .into_iter()
                .find(|host| host.endpoint == endpoint)
                .map(|host| host.fleets)
                .unwrap_or_default()
                .into_iter()
                .filter(|fleet| !attempted.contains(&fleet.id))
                .collect();
            if fresh.is_empty() {
                if !left.is_empty() {
                    break;
                }
                let signed = &attempted;
                let forgotten = self
                    .forget_host_when(
                        endpoint,
                        || {
                            sessions
                                .hosts()
                                .into_iter()
                                .find(|host| host.endpoint == endpoint)
                                .is_none_or(|host| {
                                    host.fleets.iter().all(|fleet| signed.contains(&fleet.id))
                                })
                        },
                        || clear.take().expect("clear runs once")(),
                    )
                    .await;
                match forgotten {
                    Ok(true) => {
                        done = true;
                        break;
                    }
                    Ok(false) => continue,
                    Err(error) => {
                        supervisor.release(&holding.take()).await;
                        return Err(error);
                    }
                }
            }
            let ids: Vec<String> = fresh.iter().map(|fleet| fleet.id.clone()).collect();
            holding.add(&ids);
            attempted.extend(ids);
            for fleet in fresh {
                let fate = if down {
                    Fate::Unreachable
                } else {
                    let verdict = sign_out_fleet(self, sessions, &fleet.id).await;
                    down = verdict.host_down;
                    verdict.fate
                };
                if fate != Fate::Done {
                    left.push(Left {
                        id: fleet.id,
                        name: fleet.name,
                        fate,
                    });
                }
            }
        }
        supervisor.release(&holding.take()).await;
        Ok(if done {
            SignOut::Done
        } else {
            SignOut::Left(left)
        })
    }

    #[cfg(test)]
    fn arm_gate(&self, gate: std::sync::Arc<Gate>) {
        *self.gate.lock().unwrap() = Some(gate);
    }

    #[cfg(test)]
    async fn pass_gate(&self) {
        let gate = self.gate.lock().unwrap().take();
        if let Some(gate) = gate {
            gate.reached.notify_one();
            gate.resume.notified().await;
        }
    }

    pub async fn pair(&self, sessions: &Sessions, name: &str) -> Result<Vec<Paired>, PairError> {
        let pending = self.pairing.lock().unwrap().pending().cloned();
        if pending.is_some_and(|link| sessions.held_elsewhere(&link.fleet, &link.endpoint_id)) {
            return Err(PairError::Held);
        }
        let (link, generation) = {
            let mut pairing = self.pairing.lock().unwrap();
            let link = pairing.take();
            let generation = link
                .as_ref()
                .map_or(0, |link| pairing.generation(&link.endpoint_id));
            (link, generation)
        };
        let link = link.ok_or(PairError::NoPending)?;
        let target = link.target().map_err(|_| PairError::NoPending)?;
        let dialer = Dialer::new(self.dialers.endpoint(), Some(target));
        let redeemed = redeem(&dialer, &link, name).await;
        dialer.disconnect().await;
        match redeemed {
            Ok(paired) => self.settle(sessions, &link, generation, paired).await,
            Err(error) => {
                self.pairing.lock().unwrap().restore(link);
                Err(error)
            }
        }
    }

    async fn settle(
        &self,
        sessions: &Sessions,
        link: &Link,
        generation: u64,
        paired: Vec<Paired>,
    ) -> Result<Vec<Paired>, PairError> {
        #[cfg(test)]
        self.pass_gate().await;
        let target = link.target().map_err(|_| PairError::NoPending)?;
        {
            let _store = self.store.lock().unwrap();
            let pairing = self.pairing.lock().unwrap();
            if pairing.generation(&link.endpoint_id) != generation {
                return Err(PairError::NoPending);
            }
            sessions
                .pair(&link.endpoint_id, link.relay.as_deref(), &paired)
                .map_err(|refusal| match refusal {
                    Refusal::Held => PairError::HeldAfter,
                    Refusal::NotSaved => PairError::NotSaved,
                })?;
        }
        self.dialers.host(&link.endpoint_id, target).await;
        if !sessions
            .hosts()
            .iter()
            .any(|host| host.endpoint == link.endpoint_id)
        {
            self.dialers.remove(&link.endpoint_id).await;
            return Err(PairError::NoPending);
        }
        Ok(paired)
    }

    pub async fn reconnect_on_resume(&self, then: impl FnOnce()) {
        let mut checks = tokio::task::JoinSet::new();
        for dialer in self.dialers.all() {
            checks.spawn(async move { dialer.check().await });
        }
        checks.join_all().await;
        then();
    }

    pub async fn reconnect(&self, then: impl FnOnce()) {
        for dialer in self.dialers.all() {
            dialer.disconnect().await;
        }
        then();
    }

    pub fn network_changes(&self) -> watch::Receiver<u64> {
        self.network_changes.subscribe()
    }

    pub async fn network_change(&self, then: impl FnOnce()) {
        for dialer in self.dialers.all() {
            dialer.network_changed();
        }
        self.dialers.endpoint().network_change().await;
        self.network_changes.send_modify(|count| *count += 1);
        then();
    }

    pub fn asleep(&self) -> bool {
        self.duty.asleep.load(Ordering::SeqCst)
    }

    pub async fn sleep(&self) {
        let _turn = self.duty.power.lock().await;
        if self.duty.asleep.swap(true, Ordering::SeqCst) {
            return;
        }
        self.within(CLOSE_LIMIT, self.dialers.close()).await;
        self.duty.sleeps.fetch_add(1, Ordering::Relaxed);
    }

    pub async fn wake(&self) -> Result<(), StartError> {
        let _turn = self.duty.power.lock().await;
        if !self.asleep() {
            return Ok(());
        }
        self.reopen().await?;
        self.duty.asleep.store(false, Ordering::SeqCst);
        self.duty.wakes.fetch_add(1, Ordering::Relaxed);
        Ok(())
    }

    pub async fn poll_asleep(
        &self,
        poll: impl Future<Output = bool>,
    ) -> Result<Polled, StartError> {
        self.poll_asleep_within(POLL_DEADLINE, poll).await
    }

    pub async fn poll_asleep_within(
        &self,
        deadline: Duration,
        poll: impl Future<Output = bool>,
    ) -> Result<Polled, StartError> {
        let _turn = self.duty.power.lock().await;
        if !self.asleep() {
            return Ok(Polled::Live);
        }
        self.reopen().await?;
        let reached = timeout(deadline, poll).await.unwrap_or(false);
        self.within(CLOSE_LIMIT, self.dialers.close()).await;
        self.duty.polls.fetch_add(1, Ordering::Relaxed);
        Ok(if reached {
            Polled::Reached
        } else {
            Polled::Missed
        })
    }

    async fn reopen(&self) -> Result<(), StartError> {
        let binding = self.binding.clone();
        let endpoint = self
            .within(BIND_LIMIT, async move { binding.bind().await })
            .await
            .ok_or_else(|| StartError::Bind("the bind did not finish".to_owned()))??;
        self.dialers.open(endpoint);
        Ok(())
    }

    async fn within<T: Send + 'static>(
        &self,
        limit: Duration,
        work: impl Future<Output = T> + Send + 'static,
    ) -> Option<T> {
        timeout(limit, tokio::spawn(work)).await.ok()?.ok()
    }

    pub async fn report(&self) -> String {
        let dialers = self.dialers.all();
        let mut connected = 0;
        for dialer in &dialers {
            connected += usize::from(dialer.connected().await);
        }
        let iroh = match dialers.first() {
            Some(dialer) => dialer.report().await,
            None => Dialer::new(self.dialers.endpoint(), None).report().await,
        };
        format!(
            "{iroh} hosts={} connected={connected} network_changes={} state={} sleeps={} wakes={} polls={}",
            dialers.len(),
            *self.network_changes.borrow(),
            if self.asleep() { "asleep" } else { "live" },
            self.duty.sleeps.load(Ordering::Relaxed),
            self.duty.wakes.load(Ordering::Relaxed),
            self.duty.polls.load(Ordering::Relaxed),
        )
    }

    pub fn report_every(
        self: &Arc<Self>,
        period: Duration,
        emit: impl Fn(&str) + Send + Sync + 'static,
    ) -> Reporter {
        let this = self.clone();
        Reporter(tokio::spawn(async move {
            loop {
                emit(&this.report().await);
                tokio::time::sleep(period).await;
            }
        }))
    }
}

pub struct Reporter(JoinHandle<()>);

impl Drop for Reporter {
    fn drop(&mut self) {
        self.0.abort();
    }
}

#[derive(Debug)]
pub enum StartError {
    Io(io::Error),
    Bind(String),
}

impl fmt::Display for StartError {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Self::Io(error) => write!(f, "{error}"),
            Self::Bind(error) => write!(f, "cannot open the iroh endpoint: {error}"),
        }
    }
}

impl std::error::Error for StartError {}

impl From<io::Error> for StartError {
    fn from(error: io::Error) -> Self {
        Self::Io(error)
    }
}

#[cfg(test)]
mod tests {
    use std::sync::atomic::{AtomicBool, Ordering};

    use super::*;
    use crate::http::Method;
    use crate::key::CipherError;
    use crate::testutil::TempDir;

    #[tokio::test]
    async fn the_endpoint_maps_no_ports_publishes_no_address_and_keeps_the_https_probes() {
        let builder = builder(QuicTransportConfig::default());
        let text = format!("{builder:?}");
        assert!(text.contains("portmapper_config: Disabled"), "{text}");
        assert!(text.contains("https_probes: true"), "{text}");
        let endpoint = builder.bind().await.unwrap();
        let lookup = endpoint.address_lookup().unwrap();
        assert_eq!(lookup.len(), 2, "{lookup:?}");
        assert!(!format!("{lookup:?}").contains("Publisher"), "{lookup:?}");
        endpoint.close().await;
    }

    #[tokio::test]
    async fn a_network_change_reaches_the_endpoint_and_then_the_hook_and_is_counted() {
        let dir = TempDir::new();
        let companion = Companion::start(config(&dir)).await.unwrap();
        let live = companion.network_changes();
        let hooks = AtomicU64::new(0);
        companion
            .network_change(|| {
                hooks.fetch_add(1, Ordering::SeqCst);
            })
            .await;
        assert_eq!(hooks.load(Ordering::SeqCst), 1);
        assert!(companion.report().await.contains(" network_changes=1"));
        assert!(live.has_changed().unwrap());
        companion.network_change(|| {}).await;
        assert!(companion.report().await.contains(" network_changes=2"));
    }

    #[tokio::test]
    async fn a_dial_that_started_before_a_network_change_does_not_share_its_failure() {
        let dir = TempDir::new();
        let companion = Companion::start(config(&dir)).await.unwrap();
        let silent = std::net::UdpSocket::bind("127.0.0.1:0").unwrap();
        let at = silent.local_addr().unwrap();
        let identity = SecretKey::from_bytes(&[7; 32]);
        let target = iroh::EndpointAddr::new(identity.public()).with_ip_addr(at);
        let dialer = companion.dialers().host("host", target).await;
        tokio::time::pause();
        let before = async {
            let result = dialer.connection().await;
            tokio::time::resume();
            result
        };
        let back = async {
            tokio::time::sleep(Duration::from_secs(17)).await;
            companion.network_change(|| {}).await;
            drop(silent);
            let host = Endpoint::builder(presets::Minimal)
                .secret_key(identity)
                .relay_mode(iroh::RelayMode::Disabled)
                .portmapper_config(PortmapperConfig::Disabled)
                .bind_addr(at)
                .unwrap()
                .alpns(vec![ALPN.to_vec()])
                .bind()
                .await
                .unwrap();
            let accepting = host.clone();
            tokio::spawn(async move {
                while let Some(incoming) = accepting.accept().await {
                    let Ok(connecting) = incoming.accept() else {
                        continue;
                    };
                    tokio::spawn(async move {
                        if let Ok(connection) = connecting.await {
                            connection.closed().await;
                        }
                    });
                }
            });
            host
        };

        let (first, second, _host) = tokio::join!(before, dialer.connection(), back);

        assert_eq!(first.err(), Some(crate::dialer::OpenError::Unreachable));
        assert!(second.is_ok(), "{:?}", second.err());
    }

    #[tokio::test]
    async fn a_resume_runs_the_hook() {
        let dir = TempDir::new();
        let companion = Companion::start(config(&dir)).await.unwrap();
        let hooks = AtomicU64::new(0);
        companion
            .reconnect_on_resume(|| {
                hooks.fetch_add(1, Ordering::SeqCst);
            })
            .await;
        assert_eq!(hooks.load(Ordering::SeqCst), 1);
    }

    #[tokio::test]
    async fn a_reconnect_leaves_a_connection_whose_streams_the_host_no_longer_serves() {
        let dir = TempDir::new();
        let companion = Companion::start(config(&dir)).await.unwrap();
        let host = Endpoint::builder(presets::Minimal)
            .relay_mode(iroh::RelayMode::Disabled)
            .portmapper_config(PortmapperConfig::Disabled)
            .bind_addr("127.0.0.1:0")
            .unwrap()
            .alpns(vec![ALPN.to_vec()])
            .bind()
            .await
            .unwrap();
        let target = host.addr();
        tokio::spawn(async move {
            let stuck = host.accept().await.unwrap().await.unwrap();
            let served = host.accept().await.unwrap().await.unwrap();
            let (mut send, _recv) = served.accept_bi().await.unwrap();
            send.write_all(b"ok").await.unwrap();
            send.finish().unwrap();
            served.closed().await;
            drop(stuck);
        });
        let dialer = companion.dialers().host("host", target).await;
        let mut answer = [0u8; 2];
        let (_send, mut recv) = dialer.open_with(b"ask").await.unwrap();
        assert!(
            timeout(Duration::from_millis(500), recv.read(&mut answer))
                .await
                .is_err()
        );
        let hooks = AtomicU64::new(0);

        companion
            .reconnect(|| {
                hooks.fetch_add(1, Ordering::SeqCst);
            })
            .await;

        let (_send, mut recv) = dialer.open_with(b"ask").await.unwrap();
        let read = timeout(Duration::from_secs(5), recv.read(&mut answer)).await;
        assert_eq!(read.unwrap().unwrap(), 2);
        assert_eq!(hooks.load(Ordering::SeqCst), 1);
    }

    #[tokio::test]
    async fn the_report_task_ticks_until_its_reporter_is_dropped() {
        let dir = TempDir::new();
        let companion = Arc::new(Companion::start(config(&dir)).await.unwrap());
        let lines = Arc::new(AtomicU64::new(0));
        let counted = lines.clone();
        let reporter = companion.report_every(Duration::from_millis(10), move |line| {
            assert!(line.starts_with("iroh "), "{line}");
            counted.fetch_add(1, Ordering::SeqCst);
        });
        let deadline = std::time::Instant::now() + Duration::from_secs(10);
        while lines.load(Ordering::SeqCst) < 3 && std::time::Instant::now() < deadline {
            tokio::time::sleep(Duration::from_millis(10)).await;
        }
        assert!(lines.load(Ordering::SeqCst) >= 3);
        drop(reporter);
        while Arc::strong_count(&lines) > 1 && std::time::Instant::now() < deadline {
            tokio::time::sleep(Duration::from_millis(10)).await;
        }
        assert_eq!(
            Arc::strong_count(&lines),
            1,
            "the task still owns its emitter"
        );
        let after = lines.load(Ordering::SeqCst);
        tokio::time::sleep(Duration::from_millis(100)).await;
        assert_eq!(lines.load(Ordering::SeqCst), after);
    }

    const HOST: &str = "4d92adf6fd9076ddd383c22e08f6ac6fb0ce48210b69c0f954e7e199b4d96ed6";
    const OTHER_HOST: &str = "d6e458a66697094c1bc7b54cb83fea66a8db57c49f37514944579712cd7e43c5";
    const FLEET: &str = "f0123456789ab";
    const OTHER_FLEET: &str = "fa1b2c3d4e5f6";
    const LINK: &str = "handboard://c#v=1&e=4d92adf6fd9076ddd383c22e08f6ac6fb0ce48210b69c0f954e7e199b4d96ed6&f=f0123456789ab&c=K7QM3XRD2P";
    const SECOND_LINK: &str = "handboard://c#v=1&e=d6e458a66697094c1bc7b54cb83fea66a8db57c49f37514944579712cd7e43c5&f=fa1b2c3d4e5f6&c=0123456789";

    #[derive(Default)]
    struct TestCipher(AtomicBool);

    impl KeyCipher for TestCipher {
        fn probe(&self) -> Result<(), CipherError> {
            Ok(())
        }

        fn seal(&self, plaintext: &[u8]) -> Result<Vec<u8>, CipherError> {
            if self.0.load(Ordering::SeqCst) {
                return Err(CipherError::Io(io::Error::other("the keystore refused")));
            }
            Ok(plaintext.to_vec())
        }

        fn open(&self, sealed: &[u8]) -> Result<Vec<u8>, CipherError> {
            Ok(sealed.to_vec())
        }
    }

    fn config(dir: &TempDir) -> CompanionConfig {
        CompanionConfig {
            data_dir: dir.path().to_owned(),
            cipher: Arc::new(TestCipher::default()),
        }
    }

    fn sessions(dir: &TempDir) -> Sessions {
        Sessions::open(dir.path(), Arc::new(TestCipher::default())).unwrap()
    }

    fn answered(id: &str) -> Vec<Paired> {
        vec![Paired {
            id: id.to_owned(),
            name: "orchard".to_owned(),
            value: format!("7.{}", "ab".repeat(32)),
        }]
    }

    fn take(companion: &Companion) -> (Link, u64) {
        let mut pairing = companion.pairing.lock().unwrap();
        let link = pairing.take().unwrap();
        let generation = pairing.generation(&link.endpoint_id);
        (link, generation)
    }

    async fn target(companion: &Companion, host: &str) -> Option<String> {
        companion
            .dialers()
            .get(host)?
            .target()
            .await
            .map(|target| target.id.to_string())
    }

    async fn routed(companion: &Companion, sessions: &Sessions, fleet: &str) -> Option<Dialer> {
        let cookie = sessions.cookie(fleet).unwrap_or_default();
        companion.route(sessions, fleet, &cookie).await
    }

    async fn paired_with(companion: &Companion, sessions: &Sessions, link: &str, fleet: &str) {
        companion.offer_link(sessions, link).unwrap();
        let (link, generation) = take(companion);
        companion
            .settle(sessions, &link, generation, answered(fleet))
            .await
            .unwrap();
    }

    #[tokio::test]
    async fn the_phone_id_is_the_short_form_of_its_own_endpoint_id() {
        let dir = TempDir::new();
        let companion = Companion::start(config(&dir)).await.unwrap();
        let endpoint = companion.dialers().endpoint().id().to_string();

        assert_eq!(endpoint.len(), 64);
        assert_eq!(
            companion.phone_id(),
            format!("{}…{}", &endpoint[..4], &endpoint[60..])
        );
    }

    #[tokio::test]
    async fn a_request_for_a_fleet_no_host_holds_says_so() {
        let dir = TempDir::new();
        let companion = Companion::start(config(&dir)).await.unwrap();
        let request = Request::new(
            Method::Get,
            FLEET,
            "/api/v1/status",
            Some("hand_phone_f0123456789ab=abc"),
            None,
            &[],
        )
        .unwrap();

        let result = companion
            .request(
                &sessions(&dir),
                FLEET,
                "hand_phone_f0123456789ab=abc",
                &request,
            )
            .await;

        assert_eq!(result.err(), Some(RequestError::NoHost));
    }

    #[tokio::test]
    async fn offering_a_link_dials_nothing_until_it_is_paired() {
        let dir = TempDir::new();
        let companion = Companion::start(config(&dir)).await.unwrap();
        let offer = companion.offer_link(&sessions(&dir), LINK).unwrap();
        assert_eq!(offer.host, "4d92…6ed6");
        assert!(companion.dialers().all().is_empty());
    }

    #[tokio::test]
    async fn a_link_with_surrounding_whitespace_is_accepted() {
        let dir = TempDir::new();
        let companion = Companion::start(config(&dir)).await.unwrap();
        let padded = format!("\n\t {LINK} \r\n");
        let offer = companion.offer_link(&sessions(&dir), &padded).unwrap();
        assert_eq!(offer.host, "4d92…6ed6");
        assert_eq!(
            companion.pending_offer(&sessions(&dir)).unwrap().host,
            offer.host
        );
    }

    #[tokio::test]
    async fn a_second_link_keeps_the_pending_confirmation() {
        let dir = TempDir::new();
        let companion = Companion::start(config(&dir)).await.unwrap();
        let first = companion.offer_link(&sessions(&dir), LINK).unwrap();
        assert_eq!(
            companion
                .offer_link(&sessions(&dir), SECOND_LINK)
                .unwrap_err(),
            OfferError::Pending
        );
        assert_eq!(
            companion.pending_offer(&sessions(&dir)).unwrap().host,
            first.host
        );
    }

    #[tokio::test]
    async fn pairing_without_a_pending_link_says_so() {
        let dir = TempDir::new();
        let companion = Companion::start(config(&dir)).await.unwrap();
        let result = companion.pair(&sessions(&dir), "Pixel").await;
        assert_eq!(result.err(), Some(PairError::NoPending));
    }

    #[tokio::test]
    async fn a_pairing_that_cannot_reach_the_host_changes_nothing_and_stays_pending() {
        let dir = TempDir::new();
        let companion = Companion::start(config(&dir)).await.unwrap();
        let sessions = sessions(&dir);
        paired_with(&companion, &sessions, LINK, FLEET).await;
        companion.offer_link(&sessions, SECOND_LINK).unwrap();

        let result = companion.pair(&sessions, "Pixel").await;

        assert!(matches!(result.err(), Some(PairError::Request(_))));
        assert!(companion.pending_offer(&sessions).is_some());
        assert_eq!(sessions.hosts().len(), 1);
        assert_eq!(companion.dialers().all().len(), 1);
    }

    #[tokio::test]
    async fn a_fleet_held_through_another_host_is_refused_before_that_host_is_asked() {
        let dir = TempDir::new();
        let companion = Companion::start(config(&dir)).await.unwrap();
        let sessions = sessions(&dir);
        paired_with(&companion, &sessions, LINK, FLEET).await;
        let copied = format!("handboard://c#v=1&e={OTHER_HOST}&f={FLEET}&c=0123456789");
        companion.offer_link(&sessions, &copied).unwrap();

        let result = companion.pair(&sessions, "Pixel").await;

        assert_eq!(result.err(), Some(PairError::Held));
        assert!(companion.pending_offer(&sessions).is_some());
        assert_eq!(sessions.hosts().len(), 1);
        assert!(companion.dialers().get(OTHER_HOST).is_none());
        assert!(PairError::Held.message().contains("fleet ID"));
    }

    #[tokio::test]
    async fn a_set_that_names_a_fleet_held_through_another_host_is_refused_whole() {
        let dir = TempDir::new();
        let companion = Companion::start(config(&dir)).await.unwrap();
        let sessions = sessions(&dir);
        paired_with(&companion, &sessions, LINK, FLEET).await;
        companion.offer_link(&sessions, SECOND_LINK).unwrap();
        let (link, generation) = take(&companion);
        let mut set = answered(OTHER_FLEET);
        set.extend(answered(FLEET));

        let result = companion.settle(&sessions, &link, generation, set).await;

        assert_eq!(result.err(), Some(PairError::HeldAfter));
        assert_eq!(sessions.hosts().len(), 1);
        assert!(companion.dialers().get(OTHER_HOST).is_none());
        assert!(PairError::HeldAfter.message().contains("unfinished device"));
    }

    #[tokio::test]
    async fn a_second_host_is_added_beside_the_first_and_each_fleet_routes_to_its_own() {
        let dir = TempDir::new();
        let companion = Companion::start(config(&dir)).await.unwrap();
        let sessions = sessions(&dir);
        paired_with(&companion, &sessions, LINK, FLEET).await;
        paired_with(&companion, &sessions, SECOND_LINK, OTHER_FLEET).await;

        assert!(companion.pending_offer(&sessions).is_none());
        assert_eq!(sessions.hosts().len(), 2);
        assert_eq!(target(&companion, HOST).await.as_deref(), Some(HOST));
        assert_eq!(
            target(&companion, OTHER_HOST).await.as_deref(),
            Some(OTHER_HOST)
        );
        let first = routed(&companion, &sessions, FLEET).await.unwrap();
        let second = routed(&companion, &sessions, OTHER_FLEET).await.unwrap();
        assert!(!first.same(&second));
        assert_eq!(first.target().await.unwrap().id.to_string(), HOST);
        assert_eq!(second.target().await.unwrap().id.to_string(), OTHER_HOST);
        assert!(
            routed(&companion, &sessions, "f999999999999")
                .await
                .is_none()
        );
    }

    #[tokio::test]
    async fn a_relay_from_the_link_is_the_hosts_and_a_repair_takes_the_new_one() {
        let dir = TempDir::new();
        let companion = Companion::start(config(&dir)).await.unwrap();
        let sessions = sessions(&dir);
        let relayed = format!("{LINK}&r=https%3A%2F%2Frelay.example.test%3A7842%2F");
        paired_with(&companion, &sessions, &relayed, FLEET).await;
        let dialer = routed(&companion, &sessions, FLEET).await.unwrap();
        assert_eq!(dialer.target().await.unwrap().relay_urls().count(), 1);

        paired_with(&companion, &sessions, LINK, FLEET).await;

        assert_eq!(sessions.hosts()[0].relay, None);
        let dialer = routed(&companion, &sessions, FLEET).await.unwrap();
        assert_eq!(dialer.target().await.unwrap().relay_urls().count(), 0);
        assert_eq!(companion.dialers().all().len(), 1);
    }

    #[tokio::test]
    async fn a_cancel_and_a_new_offer_during_a_pairing_do_not_redirect_what_it_commits() {
        let dir = TempDir::new();
        let companion = Companion::start(config(&dir)).await.unwrap();
        let sessions = sessions(&dir);
        companion.offer_link(&sessions, SECOND_LINK).unwrap();
        let (link, generation) = take(&companion);
        assert!(companion.pending_offer(&sessions).is_none());
        companion.cancel_pairing();
        companion.offer_link(&sessions, LINK).unwrap();

        companion
            .settle(&sessions, &link, generation, answered(OTHER_FLEET))
            .await
            .unwrap();

        assert_eq!(sessions.hosts()[0].endpoint, OTHER_HOST);
        assert_eq!(
            target(&companion, OTHER_HOST).await.as_deref(),
            Some(OTHER_HOST)
        );
        assert_eq!(
            companion.pending_offer(&sessions).unwrap().host,
            "4d92…6ed6"
        );
    }

    #[tokio::test]
    async fn a_pairing_that_cannot_be_saved_leaves_no_host_and_no_dialer() {
        let dir = TempDir::new();
        let cipher = Arc::new(TestCipher::default());
        let companion = Companion::start(CompanionConfig {
            data_dir: dir.path().to_owned(),
            cipher: cipher.clone(),
        })
        .await
        .unwrap();
        let sessions = Sessions::open(dir.path(), cipher.clone()).unwrap();
        companion.offer_link(&sessions, SECOND_LINK).unwrap();
        let (link, generation) = take(&companion);
        cipher.0.store(true, Ordering::SeqCst);

        let result = companion
            .settle(&sessions, &link, generation, answered(OTHER_FLEET))
            .await;

        assert_eq!(result.err(), Some(PairError::NotSaved));
        assert!(sessions.hosts().is_empty());
        assert!(companion.dialers().all().is_empty());
    }

    #[tokio::test]
    async fn a_pairing_taken_before_a_forget_does_not_keep_the_host() {
        let dir = TempDir::new();
        let companion = Companion::start(config(&dir)).await.unwrap();
        let sessions = sessions(&dir);
        companion.offer_link(&sessions, SECOND_LINK).unwrap();
        let (link, generation) = take(&companion);

        companion.forget_all(|| Ok(())).await.unwrap();
        let result = companion
            .settle(&sessions, &link, generation, answered(OTHER_FLEET))
            .await;

        assert_eq!(result.err(), Some(PairError::NoPending));
        assert!(sessions.hosts().is_empty());
        assert!(companion.dialers().all().is_empty());
    }

    #[tokio::test(flavor = "multi_thread", worker_threads = 2)]
    async fn a_forget_that_lands_while_a_pairing_commits_leaves_no_store_host_or_dialer() {
        let dir = TempDir::new();
        let companion = Companion::start(config(&dir)).await.unwrap();
        let sessions = Arc::new(sessions(&dir));
        companion.offer_link(&sessions, SECOND_LINK).unwrap();
        let (link, generation) = take(&companion);
        let (done, settled) = std::sync::mpsc::channel();
        let gate = Arc::new(Gate {
            reached: tokio::sync::Notify::new(),
            resume: tokio::sync::Notify::new(),
        });
        companion.arm_gate(gate.clone());
        let pairing = {
            let companion = companion.clone();
            let sessions = sessions.clone();
            tokio::spawn(async move {
                let result = companion
                    .settle(&sessions, &link, generation, answered(OTHER_FLEET))
                    .await;
                let _ = done.send(());
                result
            })
        };

        gate.reached.notified().await;
        let cleared = {
            let sessions = sessions.clone();
            companion
                .forget_all(move || {
                    let cleared = sessions.forget();
                    gate.resume.notify_one();
                    let _ = settled.recv_timeout(Duration::from_secs(1));
                    cleared
                })
                .await
        };

        let result = pairing.await.unwrap();
        assert!(cleared.is_ok());
        assert_eq!(result.err(), Some(PairError::NoPending));
        assert!(sessions.hosts().is_empty());
        assert!(companion.dialers().all().is_empty());
    }

    #[tokio::test(flavor = "multi_thread", worker_threads = 2)]
    async fn a_forget_that_is_clearing_does_not_stop_an_offer_or_a_cancel() {
        let dir = TempDir::new();
        let companion = Companion::start(config(&dir)).await.unwrap();
        let sessions = Arc::new(sessions(&dir));
        let (entered, entered_rx) = std::sync::mpsc::channel();
        let (release, released) = std::sync::mpsc::channel();
        let forgetting = {
            let companion = companion.clone();
            tokio::spawn(async move {
                companion
                    .forget_all(move || {
                        let _ = entered.send(());
                        released
                            .recv_timeout(Duration::from_secs(30))
                            .map_err(|_| io::Error::other("the clear was not answered"))
                    })
                    .await
            })
        };
        entered_rx.recv_timeout(Duration::from_secs(5)).unwrap();
        let (offered, offer_rx) = std::sync::mpsc::channel();
        let tapping = {
            let companion = companion.clone();
            let sessions = sessions.clone();
            std::thread::spawn(move || {
                let tap = companion.offer_link(&sessions, LINK);
                companion.cancel_pairing();
                let _ = offered.send(tap);
            })
        };
        let tapped = offer_rx.recv_timeout(Duration::from_secs(2));
        let _ = release.send(());
        tapping.join().unwrap();
        let forgotten = forgetting.await.unwrap();
        assert!(forgotten.is_ok());
        assert_eq!(
            tapped.expect("the offer and the cancel waited behind the clear"),
            Ok(Offer {
                host: "4d92…6ed6".to_owned(),
                endpoint: "4d92adf6fd9076ddd383c22e08f6ac6fb0ce48210b69c0f954e7e199b4d96ed6"
                    .to_owned(),
                claim: None,
                clash: false,
            })
        );
        assert!(companion.pending_offer(&sessions).is_none());
    }

    #[tokio::test]
    async fn forgetting_one_host_drops_its_dialer_and_leaves_the_other() {
        let dir = TempDir::new();
        let companion = Companion::start(config(&dir)).await.unwrap();
        let sessions = sessions(&dir);
        paired_with(&companion, &sessions, LINK, FLEET).await;
        paired_with(&companion, &sessions, SECOND_LINK, OTHER_FLEET).await;
        let kept = routed(&companion, &sessions, OTHER_FLEET).await.unwrap();
        let dropped = routed(&companion, &sessions, FLEET).await.unwrap();

        companion
            .forget_host(HOST, || sessions.forget_host(HOST))
            .await
            .unwrap();

        assert!(companion.dialers().get(HOST).is_none());
        assert!(dropped.target().await.is_none());
        assert!(companion.dialers().get(OTHER_HOST).unwrap().same(&kept));
        assert_eq!(kept.target().await.unwrap().id.to_string(), OTHER_HOST);
        assert!(routed(&companion, &sessions, FLEET).await.is_none());
        assert_eq!(sessions.hosts().len(), 1);
    }

    #[tokio::test]
    async fn a_cookie_whose_fleet_moved_to_another_host_gets_no_dialer() {
        let dir = TempDir::new();
        let companion = Companion::start(config(&dir)).await.unwrap();
        let sessions = sessions(&dir);
        paired_with(&companion, &sessions, LINK, FLEET).await;
        let old = sessions.cookie(FLEET).unwrap();
        companion
            .forget_host(HOST, || sessions.forget_host(HOST))
            .await
            .unwrap();
        let moved = format!("handboard://c#v=1&e={OTHER_HOST}&f={FLEET}&c=0123456789");
        companion.offer_link(&sessions, &moved).unwrap();
        let (link, generation) = take(&companion);
        let fresh = vec![Paired {
            id: FLEET.to_owned(),
            name: "orchard".to_owned(),
            value: format!("8.{}", "cd".repeat(32)),
        }];
        companion
            .settle(&sessions, &link, generation, fresh)
            .await
            .unwrap();

        assert!(companion.route(&sessions, FLEET, &old).await.is_none());
        let current = sessions.cookie(FLEET).unwrap();
        let dialer = companion.route(&sessions, FLEET, &current).await.unwrap();
        assert_eq!(dialer.target().await.unwrap().id.to_string(), OTHER_HOST);
        assert!(companion.dialers().get(HOST).is_none());
    }

    #[tokio::test]
    async fn forgetting_one_host_does_not_close_the_pairing_of_another() {
        let dir = TempDir::new();
        let companion = Companion::start(config(&dir)).await.unwrap();
        let sessions = sessions(&dir);
        paired_with(&companion, &sessions, LINK, FLEET).await;
        companion.offer_link(&sessions, SECOND_LINK).unwrap();
        let (link, generation) = take(&companion);

        companion
            .forget_host(HOST, || sessions.forget_host(HOST))
            .await
            .unwrap();
        let settled = companion
            .settle(&sessions, &link, generation, answered(OTHER_FLEET))
            .await;

        assert!(settled.is_ok());
        assert_eq!(sessions.hosts().len(), 1);
        assert_eq!(sessions.hosts()[0].endpoint, OTHER_HOST);
    }

    #[tokio::test]
    async fn forgetting_the_host_leaves_the_other_dialer_reachable() {
        let dir = TempDir::new();
        let companion = Companion::start(config(&dir)).await.unwrap();
        let sessions = sessions(&dir);
        paired_with(&companion, &sessions, LINK, FLEET).await;
        paired_with(&companion, &sessions, SECOND_LINK, OTHER_FLEET).await;
        let other = routed(&companion, &sessions, OTHER_FLEET).await.unwrap();

        companion
            .forget_host(HOST, || sessions.forget_host(HOST))
            .await
            .unwrap();

        assert!(companion.dialers().get(OTHER_HOST).unwrap().same(&other));
        assert_eq!(other.target().await.unwrap().id.to_string(), OTHER_HOST);
        assert!(companion.dialers().get(HOST).is_none());
    }

    #[tokio::test]
    async fn forgetting_everything_drops_every_dialer_target() {
        let dir = TempDir::new();
        let companion = Companion::start(config(&dir)).await.unwrap();
        let sessions = sessions(&dir);
        paired_with(&companion, &sessions, LINK, FLEET).await;
        paired_with(&companion, &sessions, SECOND_LINK, OTHER_FLEET).await;
        let first = routed(&companion, &sessions, FLEET).await.unwrap();
        let second = routed(&companion, &sessions, OTHER_FLEET).await.unwrap();

        companion.forget_all(|| sessions.forget()).await.unwrap();

        assert!(companion.dialers().all().is_empty());
        assert!(first.target().await.is_none());
        assert!(second.target().await.is_none());
        assert!(sessions.hosts().is_empty());
    }

    #[tokio::test]
    async fn routing_finds_the_host_of_its_fleet_with_only_that_fleets_cookie() {
        let dir = TempDir::new();
        let companion = Companion::start(config(&dir)).await.unwrap();
        let sessions = sessions(&dir);
        assert!(
            companion
                .route(&sessions, FLEET, "hand_phone_f0123456789ab=1.x")
                .await
                .is_none()
        );
        paired_with(&companion, &sessions, LINK, FLEET).await;
        paired_with(&companion, &sessions, SECOND_LINK, OTHER_FLEET).await;

        let cookie = sessions.cookie(FLEET).unwrap();
        assert_eq!(cookie, format!("hand_phone_{FLEET}=7.{}", "ab".repeat(32)));
        let dialer = companion.route(&sessions, FLEET, &cookie).await.unwrap();
        assert_eq!(dialer.target().await.unwrap().id.to_string(), HOST);

        let other = sessions.cookie(OTHER_FLEET).unwrap();
        let dialer = companion
            .route(&sessions, OTHER_FLEET, &other)
            .await
            .unwrap();
        assert_eq!(dialer.target().await.unwrap().id.to_string(), OTHER_HOST);
        assert!(
            companion
                .route(&sessions, OTHER_FLEET, &cookie)
                .await
                .is_none()
        );
    }

    #[tokio::test]
    async fn a_new_dialer_made_while_asleep_is_down_and_wake_opens_every_one() {
        let dir = TempDir::new();
        let companion = Companion::start(config(&dir)).await.unwrap();
        let sessions = sessions(&dir);
        paired_with(&companion, &sessions, LINK, FLEET).await;
        companion.sleep().await;
        paired_with(&companion, &sessions, SECOND_LINK, OTHER_FLEET).await;

        let dialers = companion.dialers().all();
        assert_eq!(dialers.len(), 2);
        assert!(dialers.iter().all(Dialer::is_down));

        companion.wake().await.unwrap();

        assert!(dialers.iter().all(|dialer| !dialer.is_down()));
        let live = companion.dialers().endpoint();
        assert!(!live.is_closed());
        assert!(
            dialers
                .iter()
                .all(|dialer| dialer.endpoint().id() == live.id())
        );
    }

    #[test]
    fn a_poll_may_run_for_thirty_seconds() {
        assert_eq!(POLL_DEADLINE, Duration::from_secs(30));
    }

    #[tokio::test]
    async fn a_poll_that_outlasts_its_deadline_is_missed_and_the_endpoint_is_closed_again() {
        let dir = TempDir::new();
        let companion = Companion::start(config(&dir)).await.unwrap();
        let sessions = sessions(&dir);
        paired_with(&companion, &sessions, LINK, FLEET).await;
        paired_with(&companion, &sessions, SECOND_LINK, OTHER_FLEET).await;
        companion.sleep().await;

        let polled = companion
            .poll_asleep_within(Duration::from_millis(50), std::future::pending())
            .await
            .unwrap();

        assert_eq!(polled, Polled::Missed);
        assert!(companion.asleep() && companion.dialers().is_down());
        assert!(companion.dialers().all().iter().all(Dialer::is_down));
        assert!(companion.dialers().endpoint().is_closed());
        assert!(companion.report().await.contains(" polls=1"));
        companion.wake().await.unwrap();
        assert!(!companion.asleep());
    }

    #[tokio::test]
    async fn a_wake_that_lands_in_a_poll_waits_for_it() {
        let dir = TempDir::new();
        let companion = Arc::new(Companion::start(config(&dir)).await.unwrap());
        companion.sleep().await;
        let release = Arc::new(tokio::sync::Notify::new());
        let inside = Arc::new(tokio::sync::Notify::new());

        let polling = tokio::spawn({
            let (companion, release, inside) = (companion.clone(), release.clone(), inside.clone());
            async move {
                companion
                    .poll_asleep(async {
                        inside.notify_one();
                        release.notified().await;
                        true
                    })
                    .await
            }
        });
        inside.notified().await;
        let mut waking = tokio::spawn({
            let companion = companion.clone();
            async move { companion.wake().await }
        });

        assert!(
            timeout(Duration::from_millis(300), &mut waking)
                .await
                .is_err()
        );
        assert!(companion.asleep());
        release.notify_one();
        assert_eq!(polling.await.unwrap().unwrap(), Polled::Reached);
        waking.await.unwrap().unwrap();
        assert!(!companion.asleep());
    }

    #[tokio::test]
    async fn a_bind_or_close_that_hangs_gives_up_and_leaves_the_next_call_free() {
        let dir = TempDir::new();
        let companion = Companion::start(config(&dir)).await.unwrap();
        let binds = companion.binding.binds.clone();
        let closing = companion.dialers.closing();
        let patience = Duration::from_secs(120);

        closing.hold(true);
        tokio::time::pause();
        timeout(patience, companion.sleep())
            .await
            .expect("sleep returns");
        assert!(companion.asleep() && companion.dialers().is_down());
        tokio::time::resume();
        let polled = timeout(
            patience,
            companion.poll_asleep(async {
                tokio::time::pause();
                true
            }),
        )
        .await
        .expect("poll returns");
        assert_eq!(polled.unwrap(), Polled::Reached);
        tokio::time::resume();
        closing.hold(false);
        timeout(Duration::from_secs(30), closing.finished(2))
            .await
            .expect("the late closes finish");

        binds.hold(true);
        tokio::time::pause();
        let woken = timeout(patience, companion.wake())
            .await
            .expect("wake returns");
        assert!(woken.is_err() && companion.asleep());
        let polled = timeout(patience, companion.poll_asleep(std::future::ready(true)))
            .await
            .expect("poll returns");
        assert!(polled.is_err() && companion.asleep());
        tokio::time::resume();
        binds.hold(false);
        companion.wake().await.unwrap();
        assert!(!companion.asleep() && !companion.dialers().endpoint().is_closed());
    }

    #[tokio::test]
    async fn a_claim_never_reaches_the_store_or_the_host_label() {
        let dir = TempDir::new();
        let companion = Companion::start(config(&dir)).await.unwrap();
        let sessions = sessions(&dir);
        let claim = "work-laptop";
        let offer = companion
            .offer_link(&sessions, &format!("{LINK}&n={claim}"))
            .unwrap();
        assert_eq!(offer.claim.as_deref(), Some(claim));
        let (link, generation) = take(&companion);
        companion
            .settle(&sessions, &link, generation, answered(FLEET))
            .await
            .unwrap();

        let hosts = sessions.hosts();
        assert_eq!(hosts.len(), 1);
        assert_eq!(hosts[0].name, "4d92…6ed6");
        let mut folders = vec![dir.path().to_owned()];
        let mut scanned = Vec::new();
        while let Some(folder) = folders.pop() {
            for entry in std::fs::read_dir(folder).unwrap() {
                let path = entry.unwrap().path();
                if path.is_dir() {
                    folders.push(path);
                    continue;
                }
                let bytes = std::fs::read(&path).unwrap();
                assert!(
                    !bytes
                        .windows(claim.len())
                        .any(|part| part == claim.as_bytes()),
                    "{} holds the claim",
                    path.display()
                );
                scanned.push(path);
            }
        }
        assert!(
            scanned
                .iter()
                .any(|path| path.ends_with("sessions/sessions.sealed"))
        );
    }

    #[tokio::test]
    async fn a_claim_clashes_only_with_the_verified_name_of_another_host() {
        let dir = TempDir::new();
        let companion = Companion::start(config(&dir)).await.unwrap();
        let sessions = sessions(&dir);
        paired_with(&companion, &sessions, LINK, FLEET).await;
        sessions.name_host(HOST, br#"{"host":"work-laptop"}"#);

        let offer = |link: String| {
            let offer = companion.offer_link(&sessions, &link).unwrap();
            companion.cancel_pairing();
            offer
        };
        assert!(offer(format!("{SECOND_LINK}&n=work-laptop")).clash);
        assert!(!offer(format!("{SECOND_LINK}&n=work-laptop2")).clash);
        assert!(!offer(format!("{SECOND_LINK}&n=work")).clash);
        assert!(!offer(SECOND_LINK.to_owned()).clash);
        assert!(!offer(format!("{LINK}&n=work-laptop")).clash);
    }

    #[tokio::test]
    async fn a_claim_never_clashes_with_a_host_that_has_no_verified_name() {
        let dir = TempDir::new();
        let companion = Companion::start(config(&dir)).await.unwrap();
        let sessions = sessions(&dir);
        paired_with(&companion, &sessions, LINK, FLEET).await;

        let offer = companion
            .offer_link(&sessions, &format!("{SECOND_LINK}&n=4d92"))
            .unwrap();
        assert_eq!((offer.claim.as_deref(), offer.clash), (Some("4d92"), false));
    }
}
