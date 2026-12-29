//! DeskLoop macOS verification runs in a disposable, re-signed copy only.
//! Validate before constructing the event loop. A failed check must never
//! silently fall back to a visible window or the installed Core.
use std::env;
use std::os::unix::fs::FileTypeExt;
use std::path::{Path, PathBuf};
use std::time::Duration;

const MARKER: &str = "HOMEROLL_HIDDEN_FIXTURE_V1";

fn fixture_id(id: &str) -> bool {
    ["com.homeroll.app.dev.verify.", "com.homeroll.app.dev.upgradetest."]
        .iter()
        .any(|prefix| id.strip_prefix(prefix).is_some_and(|suffix| !suffix.is_empty()))
}

fn local_url(url: &str) -> bool {
    url.strip_prefix("http://127.0.0.1:")
        .and_then(|port| port.parse::<u16>().ok())
        .is_some_and(|port| port > 0 && port != 47891)
}

fn private_path(path: &Path) -> bool {
    let Ok(path) = path.canonicalize() else { return false };
    path.strip_prefix("/private/tmp")
        .is_ok_and(|subpath| subpath.components().count() >= 2)
}

fn profile_dir() -> PathBuf {
    env::var_os("HOME").map(PathBuf::from).unwrap_or_default()
}

fn quit_file() -> Option<PathBuf> {
    env::var_os("HOMEROLL_VERIFY_QUIT_FILE").map(PathBuf::from)
}

fn valid_bundle(bundle: &Path) -> bool {
    let meta = super::read_bundle_plist_meta(bundle);
    let Ok(xml) = std::fs::read_to_string(bundle.join("Contents/Info.plist")) else {
        return false;
    };
    private_path(bundle)
        && meta.channel.as_deref() == Some("dev")
        && meta.bundle_id.as_deref().is_some_and(fixture_id)
        && xml.split_once("<key>LSUIElement</key>")
            .is_some_and(|(_, rest)| rest.trim_start().starts_with("<true/>"))
}

// The replacement must support hidden mode too, before the swapper launches it.
pub(super) fn valid_upgrade(bundle: &Path, executable: &str) -> bool {
    valid_bundle(bundle)
        && std::fs::read(bundle.join("Contents/MacOS").join(executable))
            .is_ok_and(|bytes| bytes.windows(MARKER.len()).any(|chunk| chunk == MARKER.as_bytes()))
}

pub(super) fn configure(context: &mut tauri::Context<tauri::Wry>) -> bool {
    let bundle = super::locate_running_app_bundle();
    let id = super::installed_metadata(bundle.as_deref()).bundle_id.unwrap_or_default();
    let requested = env::var_os("HOMEROLL_VERIFY_HIDDEN");
    if requested.is_none() && !fixture_id(&id) {
        return false;
    }
    let home = profile_dir();
    let db = PathBuf::from(env::var_os("HOMEROLL_DB").unwrap_or_default());
    let socket = PathBuf::from(env::var_os("HOMEROLL_MCP_SOCKET").unwrap_or_default());
    if requested.as_deref() != Some(std::ffi::OsStr::new("1"))
        || !bundle.as_deref().is_some_and(valid_bundle)
        || !local_url(&super::core_url())
        || !private_path(&home) || !home.is_dir()
        || env::var_os("CFFIXED_USER_HOME").as_deref() != Some(home.as_os_str())
        || !private_path(&db) || !db.is_file()
        || !private_path(&socket) || !socket.metadata().is_ok_and(|m| m.file_type().is_socket())
        || quit_file().is_some_and(|path| {
            path.exists() || path.parent().and_then(|p| p.canonicalize().ok())
                .is_none_or(|p| !p.starts_with("/private/tmp") || p == Path::new("/private/tmp"))
        })
        || !super::core_is_reachable()
    {
        eprintln!("{MARKER}: invalid or unavailable isolated fixture");
        std::process::exit(2);
    }
    let config = context.config_mut();
    config.identifier = id;
    for window in &mut config.app.windows {
        window.visible = false;
        window.focus = false;
        window.focusable = false;
        window.incognito = true;
        window.background_throttling = Some(tauri::utils::config::BackgroundThrottlingPolicy::Disabled);
    }
    // Set AppKit restoration preferences before NSApplication is created.
    unsafe { super::macos_capture::homeroll_disable_restoration() };
    true
}

pub(super) fn watch_quit(app: tauri::AppHandle) {
    if let Some(path) = quit_file() {
        std::thread::spawn(move || loop {
            std::thread::sleep(Duration::from_millis(150));
            if path.is_file() && std::fs::remove_file(&path).is_ok() {
                app.exit(0);
                break;
            }
        });
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn excludes_installed_profiles_and_service() {
        assert!(fixture_id("com.homeroll.app.dev.verify.123"));
        assert!(fixture_id("com.homeroll.app.dev.upgradetest.run"));
        assert!(!fixture_id("com.homeroll.app.dev"));
        assert!(!fixture_id("com.homeroll.app"));
        assert!(!fixture_id("com.homeroll.app.dev.verify."));
        assert!(local_url("http://127.0.0.1:49818"));
        for url in ["http://127.0.0.1:47891", "http://127.0.0.1:0", "http://localhost:8080", "http://127.0.0.1:8080/foo"] {
            assert!(!local_url(url));
        }
        assert!(!private_path(Path::new("/Applications")));
        assert!(!private_path(Path::new("/tmp")));
    }
}
