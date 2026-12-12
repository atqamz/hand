#![cfg(target_os = "linux")]

mod support;

use std::sync::Arc;
use std::time::Duration;

use hand_android_core::{Companion, CompanionConfig, Method, Paired, Polled, Request, Sessions};
use support::{Behavior, Board, PlainCipher, Sidecar, SidecarOptions, TempDir, sidecar_bin};
use tokio::time::timeout;

const SECRET: &str = "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210";
const WAIT: Duration = Duration::from_secs(10);
const HELLO: &[u8] = b"hello from the board\n";
const FLEET: &str = "f0123456789ab";

struct Rig {
    companion: Companion,
    sessions: Sessions,
    _sidecar: Sidecar,
    _dir: TempDir,
    _board: Board,
}

async fn start(bin: &std::path::Path) -> Rig {
    let board = Board::start(SECRET, Behavior::Http).await;
    let sidecar = Sidecar::start(bin, SidecarOptions::new(board.addr()).secret(SECRET));
    let dir = TempDir::new();
    let companion = Companion::start(CompanionConfig {
        data_dir: dir.path().to_path_buf(),
        cipher: Arc::new(PlainCipher),
    })
    .await
    .unwrap();
    let host = sidecar.id().to_string();
    let sessions = Sessions::open(dir.path(), Arc::new(PlainCipher)).unwrap();
    sessions
        .pair(
            &host,
            None,
            &[Paired {
                id: FLEET.to_owned(),
                name: "hand".to_owned(),
                value: format!("7.{}", "ab".repeat(32)),
            }],
        )
        .unwrap();
    companion.dialers().host(&host, sidecar.target()).await;
    Rig {
        companion,
        sessions,
        _sidecar: sidecar,
        _dir: dir,
        _board: board,
    }
}

async fn served(rig: &Rig, path: &str) -> bool {
    let cookie = rig.sessions.cookie(FLEET).unwrap_or_default();
    let Ok(request) = Request::new(Method::Get, FLEET, path, Some(&cookie), None, b"") else {
        return false;
    };
    match timeout(
        WAIT,
        rig.companion
            .request(&rig.sessions, FLEET, &cookie, &request),
    )
    .await
    {
        Ok(Ok(response)) => response.status == 200 && response.body == HELLO,
        _ => false,
    }
}

#[tokio::test]
async fn a_companion_asleep_keeps_its_identity_and_serves_again_after_wake() {
    let Some(bin) = sidecar_bin() else {
        return;
    };
    let rig = start(&bin).await;
    let phone = rig.companion.phone_id();
    assert!(served(&rig, "/api/v1/status").await);
    assert!(
        rig.companion
            .report()
            .await
            .contains(" state=live sleeps=0 wakes=0 polls=0")
    );

    rig.companion.sleep().await;

    assert!(rig.companion.asleep());
    assert!(rig.companion.dialers().is_down());
    assert!(rig.companion.dialers().endpoint().is_closed());
    assert!(!served(&rig, "/api/v1/status").await);
    assert!(
        rig.companion
            .report()
            .await
            .contains(" state=asleep sleeps=1 wakes=0 polls=0")
    );

    rig.companion.wake().await.unwrap();

    assert!(!rig.companion.asleep());
    assert!(!rig.companion.dialers().endpoint().is_closed());
    assert_eq!(rig.companion.phone_id(), phone);
    assert!(served(&rig, "/api/v1/status").await);
    assert!(
        rig.companion
            .report()
            .await
            .contains(" state=live sleeps=1 wakes=1 polls=0")
    );

    rig.companion.sleep().await;
    rig.companion.sleep().await;
    assert!(rig.companion.report().await.contains(" sleeps=2 wakes=1 "));
}

#[tokio::test]
async fn a_poll_binds_for_its_work_and_sleeps_again_and_a_live_companion_is_not_polled() {
    let Some(bin) = sidecar_bin() else {
        return;
    };
    let rig = start(&bin).await;

    let ran = std::sync::atomic::AtomicBool::new(false);
    let live = rig
        .companion
        .poll_asleep(async {
            ran.store(true, std::sync::atomic::Ordering::SeqCst);
            true
        })
        .await
        .unwrap();
    assert!(live == Polled::Live && !ran.load(std::sync::atomic::Ordering::SeqCst));

    rig.companion.sleep().await;
    let polled = rig
        .companion
        .poll_asleep(async { served(&rig, "/api/v1/status").await })
        .await
        .unwrap();

    assert!(polled == Polled::Reached);
    assert!(rig.companion.asleep());
    assert!(rig.companion.dialers().is_down());
    assert!(
        rig.companion
            .report()
            .await
            .contains(" state=asleep sleeps=1 wakes=0 polls=1")
    );
    assert!(!served(&rig, "/api/v1/status").await);

    rig.companion.wake().await.unwrap();
    assert!(served(&rig, "/api/v1/status").await);
}
