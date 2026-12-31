mod background_process;
mod desktop_session;
#[cfg(target_os = "macos")]
mod hidden_fixture;

fn verify_hidden() -> bool {
    cfg!(target_os = "macos") && std::env::var_os("HOMEROLL_VERIFY_HIDDEN").is_some()
}
mod ollama;
mod s3_vault;

use background_process::BackgroundProcess;
use base64::{engine::general_purpose::STANDARD as BASE64, Engine as _};
use std::net::{TcpStream, ToSocketAddrs};
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};
use std::sync::Mutex;
use std::time::{Duration, SystemTime, UNIX_EPOCH};
use tauri::menu::{Menu, MenuItem, PredefinedMenuItem, Submenu};
use tauri::{Emitter, LogicalSize, Manager, RunEvent, Size, WebviewWindow};

#[cfg(unix)]
use std::os::unix::process::CommandExt;

struct ManagedCore(Mutex<Option<BackgroundProcess>>);

#[derive(Clone)]
struct StagedInstall {
    staged_app_path: PathBuf,
    target_bundle_path: PathBuf,
    staging_dir: PathBuf,
    target_version: String,
    target_build: u64,
    executable_name: String,
}

struct PendingUpdateInstall(Mutex<Option<StagedInstall>>);

#[derive(Default)]
struct BundlePlistMeta {
    short_version: Option<String>,
    bundle_version: Option<String>,
    bundle_id: Option<String>,
    channel: Option<String>,
    display_name: Option<String>,
    executable: Option<String>,
}

#[derive(serde::Serialize)]
struct CapturePayload {
    path: String,
    width: i32,
    height: i32,
    bytes: usize,
    base64: String,
}

#[cfg(target_os = "macos")]
mod macos_capture {
    use std::ffi::{c_char, c_int, c_void, CStr, CString};
    use std::sync::mpsc;

    extern "C" {
        pub fn homeroll_disable_restoration();
        pub fn homeroll_configure_window(window: *mut c_void);
        fn homeroll_capture_wkwebview(
            wkwebview_ptr: *mut c_void,
            out_path: *const c_char,
            ctx: *mut c_void,
            cb: extern "C" fn(*mut c_void, c_int, c_int, c_int, *const c_char),
        );
    }

    type SendResult = Result<(i32, i32), String>;

    extern "C" fn capture_trampoline(
        ctx: *mut c_void,
        ok: c_int,
        width: c_int,
        height: c_int,
        err_msg: *const c_char,
    ) {
        let tx = unsafe { Box::from_raw(ctx as *mut mpsc::Sender<SendResult>) };
        if ok != 0 {
            let _ = tx.send(Ok((width, height)));
        } else {
            let msg = if err_msg.is_null() {
                "unknown capture error".to_string()
            } else {
                unsafe { CStr::from_ptr(err_msg) }
                    .to_string_lossy()
                    .into_owned()
            };
            let _ = tx.send(Err(msg));
        }
    }

    pub fn snapshot_webview(
        window: &tauri::WebviewWindow,
        out_path: &str,
    ) -> Result<(i32, i32), String> {
        let c_path = CString::new(out_path).map_err(|e| e.to_string())?;
        let (tx, rx) = mpsc::channel::<SendResult>();

        window
            .with_webview(move |platform_webview| unsafe {
                let ctx = Box::into_raw(Box::new(tx)) as *mut c_void;
                homeroll_capture_wkwebview(
                    platform_webview.inner(),
                    c_path.as_ptr(),
                    ctx,
                    capture_trampoline,
                );
            })
            .map_err(|e| format!("with_webview failed: {e}"))?;

        rx.recv_timeout(std::time::Duration::from_secs(8))
            .map_err(|_| "window capture timed out".to_string())?
    }

    extern "C" {
        fn homeroll_photos_status_cstr() -> *const c_char;
        fn homeroll_open_photos_privacy_settings();
        fn homeroll_open_privacy_pane(pane: *const c_char);
        fn homeroll_photos_request_auth(
            ctx: *mut c_void,
            cb: extern "C" fn(*mut c_void, c_int, *const c_char),
        );
        fn homeroll_photos_authorize_and_list(
            limit: c_int,
            ctx: *mut c_void,
            cb: extern "C" fn(*mut c_void, c_int, *const c_char),
        );
        fn homeroll_photos_thumbnail_b64(
            local_id: *const c_char,
            max_px: c_int,
            ctx: *mut c_void,
            cb: extern "C" fn(*mut c_void, c_int, *const c_char),
        );
        fn homeroll_photos_video_path(
            local_id: *const c_char,
            ctx: *mut c_void,
            cb: extern "C" fn(*mut c_void, c_int, *const c_char),
        );
        pub(super) fn homeroll_yike_picker_progress() -> super::YikePickerProgress;
        fn homeroll_yike_session_status() -> c_int;
        fn homeroll_yike_forget_session(
            confirm: c_int,
            ctx: *mut c_void,
            cb: extern "C" fn(*mut c_void, c_int, *const c_char),
        );
        fn homeroll_yike_picker(
            remember: c_int,
            ctx: *mut c_void,
            cb: extern "C" fn(*mut c_void, c_int, *const c_char),
        );
        fn homeroll_pick_folders(
            allow_multiple: c_int,
            allow_create: c_int,
            message: *const c_char,
            ctx: *mut c_void,
            cb: extern "C" fn(*mut c_void, c_int, *const c_char),
        );
    }

    extern "C" fn string_trampoline(ctx: *mut c_void, ok: c_int, payload: *const c_char) {
        let tx = unsafe { Box::from_raw(ctx as *mut mpsc::Sender<Result<String, String>>) };
        let text = if payload.is_null() {
            String::new()
        } else {
            unsafe { CStr::from_ptr(payload) }
                .to_string_lossy()
                .into_owned()
        };
        if ok != 0 {
            let _ = tx.send(Ok(text));
        } else {
            let _ = tx.send(Err(text));
        }
    }

    pub fn photos_status() -> String {
        let ptr = unsafe { homeroll_photos_status_cstr() };
        if ptr.is_null() {
            return "unknown".to_string();
        }
        unsafe { CStr::from_ptr(ptr) }
            .to_string_lossy()
            .into_owned()
    }

    pub fn open_photos_settings() {
        unsafe { homeroll_open_photos_privacy_settings() };
    }

    pub fn open_privacy_pane(pane: &str) {
        if let Ok(c_pane) = CString::new(pane) {
            unsafe { homeroll_open_privacy_pane(c_pane.as_ptr()) };
        }
    }

    pub fn request_photos_auth() -> Result<String, String> {
        let (tx, rx) = mpsc::channel::<Result<String, String>>();
        let ctx = Box::into_raw(Box::new(tx)) as *mut c_void;
        unsafe { homeroll_photos_request_auth(ctx, string_trampoline) };
        rx.recv_timeout(std::time::Duration::from_secs(120))
            .map_err(|_| "Apple Photos authorization timed out".to_string())?
    }

    pub fn authorize_and_list(limit: i32) -> Result<String, String> {
        let (tx, rx) = mpsc::channel::<Result<String, String>>();
        let ctx = Box::into_raw(Box::new(tx)) as *mut c_void;
        unsafe { homeroll_photos_authorize_and_list(limit as c_int, ctx, string_trampoline) };
        rx.recv_timeout(std::time::Duration::from_secs(120))
            .map_err(|_| "Apple Photos authorization/scan timed out".to_string())?
    }

    pub fn thumbnail_b64(local_id: &str, max_px: i32) -> Result<String, String> {
        let c_id = CString::new(local_id).map_err(|e| e.to_string())?;
        let (tx, rx) = mpsc::channel::<Result<String, String>>();
        let ctx = Box::into_raw(Box::new(tx)) as *mut c_void;
        unsafe {
            homeroll_photos_thumbnail_b64(
                c_id.as_ptr(),
                max_px as c_int,
                ctx,
                string_trampoline,
            )
        };
        rx.recv_timeout(std::time::Duration::from_secs(12))
            .map_err(|_| "thumbnail fetch timed out".to_string())?
    }

    pub fn video_path(local_id: &str) -> Result<String, String> {
        let c_id = CString::new(local_id).map_err(|e| e.to_string())?;
        let (tx, rx) = mpsc::channel::<Result<String, String>>();
        let ctx = Box::into_raw(Box::new(tx)) as *mut c_void;
        unsafe { homeroll_photos_video_path(c_id.as_ptr(), ctx, string_trampoline) };
        rx.recv_timeout(std::time::Duration::from_secs(30))
            .map_err(|_| "Apple Photos video fetch timed out".to_string())?
    }

    pub fn yike_session_status() -> super::YikeSessionStatus {
        let state = unsafe { homeroll_yike_session_status() };
        super::YikeSessionStatus {
            supported: state > 0,
            remember: state == 2,
        }
    }

    pub fn yike_forget_session(confirm: bool) -> Result<(), String> {
        let (tx, rx) = mpsc::channel::<Result<String, String>>();
        let ctx = Box::into_raw(Box::new(tx)) as *mut c_void;
        unsafe { homeroll_yike_forget_session(confirm as c_int, ctx, string_trampoline) };
        rx.recv().map_err(|_| "一刻相册会话清理已中断".to_string())??;
        Ok(())
    }

    pub fn yike_picker(remember: bool) -> Result<String, String> {
        let (tx, rx) = mpsc::channel::<Result<String, String>>();
        let ctx = Box::into_raw(Box::new(tx)) as *mut c_void;
        unsafe { homeroll_yike_picker(remember as c_int, ctx, string_trampoline) };
        // The user may leave the official site open during a long transfer.
        rx.recv().map_err(|_| "一刻相册窗口已断开".to_string())?
    }

    pub fn pick_folders(
        allow_multiple: bool,
        allow_create: bool,
        message: &str,
    ) -> Result<Vec<String>, String> {
        let c_msg = CString::new(message).unwrap_or_else(|_| CString::new("").unwrap());
        let (tx, rx) = mpsc::channel::<Result<String, String>>();
        let ctx = Box::into_raw(Box::new(tx)) as *mut c_void;
        unsafe {
            homeroll_pick_folders(
                if allow_multiple { 1 } else { 0 },
                if allow_create { 1 } else { 0 },
                c_msg.as_ptr(),
                ctx,
                string_trampoline,
            );
        }
        let raw_json = rx
            .recv_timeout(std::time::Duration::from_secs(300))
            .map_err(|_| "folder picker timed out".to_string())??;
        let parsed: Vec<String> = serde_json::from_str(&raw_json)
            .map_err(|e| format!("parse picked folders json: {e}"))?;
        Ok(parsed)
    }
}

fn core_url() -> String {
    std::env::var("HOMEROLL_CORE_URL")
        .ok()
        .map(|s| s.trim().trim_end_matches('/').to_string())
        .filter(|s| !s.is_empty())
        .unwrap_or_else(|| "http://127.0.0.1:47891".to_string())
}

fn core_addr() -> String {
    let url = core_url();
    let without_scheme = url
        .strip_prefix("http://")
        .or_else(|| url.strip_prefix("https://"))
        .unwrap_or(&url);
    let host_port = without_scheme.split('/').next().unwrap_or("").trim();
    if host_port.is_empty() {
        return "127.0.0.1:47891".to_string();
    }
    if host_port.contains(':') {
        host_port.to_string()
    } else {
        format!("{host_port}:47891")
    }
}

fn resolve_core_binary() -> Option<PathBuf> {
    if let Ok(explicit) = std::env::var("HOMEROLL_CORE_BIN") {
        let p = PathBuf::from(explicit);
        if p.is_file() {
            return Some(p);
        }
    }
    if let Ok(home) = std::env::var("HOME") {
        let installed = PathBuf::from(home).join(".local/bin/homeroll-core");
        if installed.is_file() {
            return Some(installed);
        }
    }
    let dev_bin = PathBuf::from("../core/bin/homeroll-core");
    if dev_bin.is_file() {
        return Some(dev_bin);
    }
    None
}

// A packaged Mac release owns the Core and its helpers. Never silently run
// an older user-installed binary if the signed bundle is incomplete.
#[cfg(target_os = "macos")]
fn bundled_core_command(bundle: &Path) -> Result<Command, String> {
    use std::os::unix::fs::PermissionsExt;

    let contents = bundle.join("Contents");
    let dir = contents.join("MacOS");
    if !bundle.is_absolute()
        || [bundle, contents.as_path(), dir.as_path()]
            .iter()
            .any(|path| !path.symlink_metadata().is_ok_and(|m| m.is_dir()))
    {
        return Err("应用目录异常，请重新安装 RollMori。".into());
    }
    let component = |name: &str| {
        let path = dir.join(name);
        if path.symlink_metadata().is_ok_and(|m| {
            m.is_file() && m.permissions().mode() & 0o111 != 0
        }) {
            Ok(path)
        } else {
            Err(format!("应用组件 {name} 缺失或不可用，请重新安装 RollMori。"))
        }
    };
    let mut cmd = Command::new(component("homeroll-core")?);
    cmd.env("HOMEROLL_APPLE_PHOTOS_BIN", component("homeroll-apple-photos")?)
        .env("HOMEROLL_VISION_HELPER", component("homeroll-vision-tagger")?);
    Ok(cmd)
}

#[cfg(all(test, target_os = "macos"))]
mod bundled_core_tests {
    use super::*;
    use std::os::unix::fs::{symlink, PermissionsExt};

    #[test]
    fn release_uses_only_executable_components_from_its_own_bundle() {
        let root = std::env::temp_dir().join(format!("rollmori-core-test-{}", std::process::id()));
        std::fs::create_dir(&root).unwrap();
        let dir = root.join("Contents/MacOS");
        std::fs::create_dir_all(&dir).unwrap();
        let core = dir.join("homeroll-core");
        let photos = dir.join("homeroll-apple-photos");
        let vision = dir.join("homeroll-vision-tagger");
        for file in [&core, &photos, &vision] {
            assert!(bundled_core_command(&root).is_err());
            std::fs::write(file, b"fixture").unwrap();
            std::fs::set_permissions(file, std::fs::Permissions::from_mode(0o700)).unwrap();
        }
        let cmd = bundled_core_command(&root).unwrap();
        assert_eq!(cmd.get_program(), core.as_os_str());
        for (key, file) in [
            ("HOMEROLL_APPLE_PHOTOS_BIN", &photos),
            ("HOMEROLL_VISION_HELPER", &vision),
        ] {
            assert!(cmd
                .get_envs()
                .any(|(k, v)| k == key && v == Some(file.as_os_str())));
        }
        std::fs::set_permissions(&vision, std::fs::Permissions::from_mode(0o600)).unwrap();
        assert!(bundled_core_command(&root).is_err());
        std::fs::remove_file(&vision).unwrap();
        symlink(&core, &vision).unwrap();
        assert!(bundled_core_command(&root).is_err());
        std::fs::remove_dir_all(root).unwrap();
    }
}

fn core_is_reachable() -> bool {
    let addr = core_addr();
    let Ok(addrs) = addr.to_socket_addrs() else {
        return false;
    };
    for sock in addrs {
        if TcpStream::connect_timeout(&sock, Duration::from_millis(200)).is_ok() {
            return true;
        }
    }
    false
}

fn start_core_if_needed(app: &tauri::AppHandle, core: &ManagedCore) -> Result<(), String> {
    let mut owned = core.0.lock().map_err(|_| "无法读取本地引擎进程状态")?;
    if core_is_reachable() || owned.as_ref().is_some_and(BackgroundProcess::is_running) {
        return Ok(());
    }
    if verify_hidden() {
        return Err("isolated Core is unavailable".into());
    }
    let addr = core_addr();
    // Feature availability must be fixed before the HTTP and MCP routes start.
    // A Release launch also overrides a channel inherited from a shell.
    let bundle = locate_running_app_bundle();
    let meta = installed_metadata(bundle.as_deref());
    let channel = installed_channel(app, &meta);
    let external_core = || {
        resolve_core_binary()
            .map(Command::new)
            .ok_or("未检测到本地引擎，请检查 ~/.local/bin/homeroll-core 是否存在")
    };
    #[cfg(target_os = "macos")]
    let mut cmd = match bundle.as_deref() {
        Some(path) if channel == "release" => bundled_core_command(path)?,
        _ => external_core()?,
    };
    #[cfg(not(target_os = "macos"))]
    let mut cmd = external_core()?;
    cmd.env("HOMEROLL_CHANNEL", channel)
        .args(["serve", "--addr", &addr])
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null());
    #[cfg(target_os = "macos")]
    {
        cmd.env_remove("HOMEROLL_OLLAMA_HELPER");
        if let Ok(exe) = std::env::current_exe() {
            if exe.is_absolute() {
                cmd.env("HOMEROLL_OLLAMA_HELPER", exe);
            }
        }
    }
    if let Ok(db) = std::env::var("HOMEROLL_DB") {
        if !db.trim().is_empty() {
            cmd.env("HOMEROLL_DB", db);
        }
    }
    if let Ok(sock) = std::env::var("HOMEROLL_MCP_SOCKET") {
        if !sock.trim().is_empty() {
            cmd.env("HOMEROLL_MCP_SOCKET", sock);
        }
    }
    *owned = Some(BackgroundProcess::spawn(&mut cmd).map_err(|e| format!("启动本地引擎失败：{e}"))?);
    Ok(())
}

fn locate_running_app_bundle() -> Option<PathBuf> {
    let exe = std::env::current_exe().ok()?;
    for ancestor in exe.ancestors() {
        if ancestor.extension().and_then(|e| e.to_str()) == Some("app") && ancestor.is_dir() {
            return Some(ancestor.to_path_buf());
        }
    }
    None
}

fn unescape_xml(raw: &str) -> String {
    raw.replace("&amp;", "&")
        .replace("&lt;", "<")
        .replace("&gt;", ">")
        .replace("&quot;", "\"")
        .replace("&apos;", "'")
}

fn parse_plist_value(xml: &str, key: &str) -> Option<String> {
    let key_tag = format!("<key>{key}</key>");
    let start = xml.find(&key_tag)?;
    let after_key = xml[start + key_tag.len()..].trim_start();
    for (open_tag, close_tag) in [("<string>", "</string>"), ("<integer>", "</integer>")] {
        if let Some(rest) = after_key.strip_prefix(open_tag) {
            let end = rest.find(close_tag)?;
            let val = unescape_xml(rest[..end].trim());
            if !val.is_empty() {
                return Some(val);
            }
        }
    }
    None
}

fn read_bundle_plist_meta(bundle_path: &Path) -> BundlePlistMeta {
    let plist_path = bundle_path.join("Contents/Info.plist");
    let Ok(xml) = std::fs::read_to_string(&plist_path) else {
        return BundlePlistMeta::default();
    };
    BundlePlistMeta {
        short_version: parse_plist_value(&xml, "CFBundleShortVersionString"),
        bundle_version: parse_plist_value(&xml, "CFBundleVersion"),
        bundle_id: parse_plist_value(&xml, "CFBundleIdentifier"),
        channel: parse_plist_value(&xml, "HomeRollChannel"),
        display_name: parse_plist_value(&xml, "CFBundleDisplayName")
            .or_else(|| parse_plist_value(&xml, "CFBundleName")),
        executable: parse_plist_value(&xml, "CFBundleExecutable"),
    }
}

fn detect_os_version() -> String {
    #[cfg(target_os = "macos")]
    {
        Command::new("sw_vers")
            .arg("-productVersion")
            .output()
            .ok()
            .and_then(|o| {
                if o.status.success() {
                    let s = String::from_utf8_lossy(&o.stdout).trim().to_string();
                    if !s.is_empty() {
                        return Some(s);
                    }
                }
                None
            })
            .unwrap_or_else(|| "14.0".to_string())
    }
    #[cfg(not(target_os = "macos"))]
    {
        String::new()
    }
}

fn detect_platform() -> String {
    match (std::env::consts::OS, std::env::consts::ARCH) {
        ("macos", "aarch64") => "darwin-aarch64".to_string(),
        ("macos", "x86_64") => "darwin-x86_64".to_string(),
        ("windows", "x86_64") => "windows-x86_64".to_string(),
        ("windows", "aarch64") => "windows-aarch64".to_string(),
        ("linux", "x86_64") => "linux-x86_64".to_string(),
        ("linux", "aarch64") => "linux-aarch64".to_string(),
        (os, arch) => format!("{os}-{arch}"),
    }
}

#[cfg(target_os = "macos")]
fn find_app_bundle_in_dir(dir: &Path) -> Option<PathBuf> {
    let entries = std::fs::read_dir(dir).ok()?;
    let mut subdirs = Vec::new();
    for entry in entries.flatten() {
        let p = entry.path();
        if p.is_dir() {
            if p.extension().and_then(|e| e.to_str()) == Some("app") {
                return Some(p);
            }
            subdirs.push(p);
        }
    }
    for sub in subdirs {
        if let Ok(inner) = std::fs::read_dir(sub) {
            for entry in inner.flatten() {
                let p = entry.path();
                if p.is_dir() && p.extension().and_then(|e| e.to_str()) == Some("app") {
                    return Some(p);
                }
            }
        }
    }
    None
}

#[cfg(target_os = "macos")]
fn extract_codesign_identity(bundle: &Path) -> (Option<String>, Option<String>) {
    let Ok(output) = Command::new("codesign")
        .arg("-dvv")
        .arg(bundle)
        .output()
    else {
        return (None, None);
    };
    let mut combined = String::from_utf8_lossy(&output.stderr).into_owned();
    if !output.stdout.is_empty() {
        combined.push('\n');
        combined.push_str(&String::from_utf8_lossy(&output.stdout));
    }
    let mut team_id: Option<String> = None;
    let mut authority: Option<String> = None;
    for line in combined.lines() {
        let trimmed = line.trim();
        if let Some(rest) = trimmed.strip_prefix("TeamIdentifier=") {
            let val = rest.trim();
            if !val.is_empty() && val != "not set" {
                team_id = Some(val.to_string());
            }
        } else if authority.is_none() {
            if let Some(rest) = trimmed.strip_prefix("Authority=") {
                let val = rest.trim();
                if !val.is_empty() {
                    authority = Some(val.to_string());
                }
            }
        }
    }
    (team_id, authority)
}

#[cfg(target_os = "macos")]
fn spawn_bundle_swapper(staged: &StagedInstall, relaunch: bool) -> Result<(), String> {
    let script = r#"
set -u
PID="$1"
TARGET="$2"
STAGED="$3"
STAGE_DIR="$4"
RELAUNCH="$5"
TEST_RELAUNCH="$6"
EXEC_NAME="$7"
ROLLBACK="${TARGET}.rollback"

i=0
while kill -0 "$PID" 2>/dev/null && [ "$i" -lt 150 ]; do
  sleep 0.2
  i=$((i + 1))
done

rm -rf "$ROLLBACK"
if ! mv "$TARGET" "$ROLLBACK"; then
  exit 1
fi
if ! mv "$STAGED" "$TARGET"; then
  mv "$ROLLBACK" "$TARGET" 2>/dev/null || true
  exit 1
fi
rm -rf "$ROLLBACK" "$STAGE_DIR" 2>/dev/null || true

if [ "$RELAUNCH" = "1" ]; then
  if [ "$TEST_RELAUNCH" = "1" ]; then
    nohup "$TARGET/Contents/MacOS/$EXEC_NAME" >/dev/null 2>&1 &
  else
    set -- -n
    [ -n "${HOMEROLL_CORE_URL:-}" ] && set -- "$@" --env "HOMEROLL_CORE_URL=$HOMEROLL_CORE_URL"
    [ -n "${HOMEROLL_DB:-}" ] && set -- "$@" --env "HOMEROLL_DB=$HOMEROLL_DB"
    [ -n "${HOMEROLL_MCP_SOCKET:-}" ] && set -- "$@" --env "HOMEROLL_MCP_SOCKET=$HOMEROLL_MCP_SOCKET"
    [ -n "${HOMEROLL_CORE_BIN:-}" ] && set -- "$@" --env "HOMEROLL_CORE_BIN=$HOMEROLL_CORE_BIN"
    open "$@" "$TARGET"
  fi
fi
"#;

    let test_relaunch = verify_hidden()
        || std::env::var("HOMEROLL_TEST_RELAUNCH")
            .map(|v| v == "1" || v.eq_ignore_ascii_case("true"))
            .unwrap_or(false);

    let mut cmd = Command::new("/bin/sh");
    cmd.arg("-c")
        .arg(script)
        .arg("homeroll-updater")
        .arg(std::process::id().to_string())
        .arg(&staged.target_bundle_path)
        .arg(&staged.staged_app_path)
        .arg(&staged.staging_dir)
        .arg(if relaunch { "1" } else { "0" })
        .arg(if test_relaunch { "1" } else { "0" })
        .arg(&staged.executable_name)
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null());

    for env_key in [
        "HOMEROLL_CORE_URL",
        "HOMEROLL_DB",
        "HOMEROLL_MCP_SOCKET",
        "HOMEROLL_CORE_BIN",
        "HOMEROLL_TEST_RELAUNCH",
        "HOMEROLL_VERIFY_HIDDEN",
        "HOMEROLL_VERIFY_QUIT_FILE",
        "HOME",
        "CFFIXED_USER_HOME",
    ] {
        if let Ok(val) = std::env::var(env_key) {
            if !val.trim().is_empty() {
                cmd.env(env_key, val);
            }
        }
    }

    #[cfg(unix)]
    {
        cmd.process_group(0);
    }

    cmd.spawn()
        .map_err(|e| format!("failed to launch updater helper: {e}"))?;
    Ok(())
}

fn installed_metadata(bundle: Option<&Path>) -> BundlePlistMeta {
    bundle.map(read_bundle_plist_meta).unwrap_or_default()
}

fn installed_channel(app: &tauri::AppHandle, meta: &BundlePlistMeta) -> &'static str {
    let identifier = meta.bundle_id.as_deref().unwrap_or(&app.config().identifier);
    let channel = meta.channel.as_deref().unwrap_or_default();
    if channel.eq_ignore_ascii_case("beta") {
        "beta"
    } else if channel.eq_ignore_ascii_case("dev")
        || identifier.ends_with(".dev")
        || meta.short_version.as_deref().map_or_else(
            || !app.package_info().version.pre.is_empty(),
            |version| version.contains('-'),
        )
    {
        "dev"
    } else {
        "release"
    }
}

#[tauri::command]
fn app_info(app: tauri::AppHandle) -> serde_json::Value {
    let bundle_path = locate_running_app_bundle();
    let plist_meta = installed_metadata(bundle_path.as_deref());
    let channel = installed_channel(&app, &plist_meta);
    let version = plist_meta
        .short_version
        .unwrap_or_else(|| app.package_info().version.to_string());
    let build = plist_meta
        .bundle_version
        .as_deref()
        .and_then(|s| s.parse::<u64>().ok())
        .unwrap_or_else(|| env!("HOMEROLL_BUILD").parse::<u64>().unwrap_or(9));
    let bundle_id = plist_meta
        .bundle_id
        .unwrap_or_else(|| app.config().identifier.clone());
    let prerelease = channel != "release" || version.contains('-');
    let name = plist_meta.display_name.unwrap_or_else(|| {
        if channel == "dev" {
            "RollMori Dev".to_string()
        } else {
            "RollMori".to_string()
        }
    });
    let bundle_path_str = bundle_path
        .as_ref()
        .map(|p| p.to_string_lossy().into_owned())
        .unwrap_or_default();

    serde_json::json!({
        "name": name,
        "version": version,
        "build": build,
        "channel": channel,
        "prerelease": prerelease,
        "bundle_id": bundle_id,
        "bundle_path": bundle_path_str,
        "os_version": detect_os_version(),
        "platform": detect_platform(),
        "min_macos": env!("HOMEROLL_MIN_MACOS"),
        "verify_hidden": verify_hidden(),
        "core_url": core_url(),
        "core_reachable": core_is_reachable()
    })
}

#[tauri::command]
async fn stage_update_install(
    app: tauri::AppHandle,
    state: tauri::State<'_, PendingUpdateInstall>,
    artifact_path: String,
    mode: String,
) -> Result<serde_json::Value, String> {
    if mode != "restart" && mode != "on_quit" {
        return Err(format!("invalid install mode: {mode}"));
    }

    #[cfg(target_os = "macos")]
    {
        let fallback_bundle_id = app.config().identifier.clone();
        let artifact_clone = artifact_path.clone();

        let staged = tauri::async_runtime::spawn_blocking(move || -> Result<StagedInstall, String> {
            let target_bundle_path = locate_running_app_bundle()
                .ok_or_else(|| "当前未从 macOS .app 应用包运行，无法执行原位替换升级".to_string())?;
            if !target_bundle_path.is_dir() {
                return Err("当前运行的应用包路径不存在".to_string());
            }

            let artifact = PathBuf::from(&artifact_clone);
            if !artifact.is_file() {
                return Err(format!("更新包文件不存在：{}", artifact.display()));
            }

            let running_meta = read_bundle_plist_meta(&target_bundle_path);
            let running_bundle_id = running_meta
                .bundle_id
                .unwrap_or(fallback_bundle_id);

            let ts = SystemTime::now()
                .duration_since(UNIX_EPOCH)
                .map(|d| d.as_millis())
                .unwrap_or(0);
            let staging_dir = PathBuf::from(format!(
                "/tmp/homeroll-update-stage-{}-{ts}",
                std::process::id()
            ));
            std::fs::create_dir_all(&staging_dir)
                .map_err(|e| format!("创建临时解压目录失败：{e}"))?;

            let cleanup_and_err = |msg: String| -> Result<StagedInstall, String> {
                let _ = std::fs::remove_dir_all(&staging_dir);
                Err(msg)
            };

            let is_zip = artifact
                .extension()
                .and_then(|e| e.to_str())
                .map(|e| e.eq_ignore_ascii_case("zip"))
                .unwrap_or(false);

            let extract_out = if is_zip {
                Command::new("ditto")
                    .arg("-xk")
                    .arg(&artifact)
                    .arg(&staging_dir)
                    .output()
            } else {
                Command::new("tar")
                    .arg("-xzf")
                    .arg(&artifact)
                    .arg("-C")
                    .arg(&staging_dir)
                    .output()
            };

            match extract_out {
                Ok(out) if out.status.success() => {}
                Ok(out) => {
                    let stderr = String::from_utf8_lossy(&out.stderr).trim().to_string();
                    return cleanup_and_err(format!("解压更新包失败：{stderr}"));
                }
                Err(e) => {
                    return cleanup_and_err(format!("执行解压命令失败：{e}"));
                }
            }

            let Some(staged_app_path) = find_app_bundle_in_dir(&staging_dir) else {
                return cleanup_and_err("更新包中未找到有效的 .app 应用包".to_string());
            };

            let staged_meta = read_bundle_plist_meta(&staged_app_path);
            let staged_bundle_id = staged_meta.bundle_id.unwrap_or_default();
            if staged_bundle_id != running_bundle_id {
                return cleanup_and_err(format!(
                    "更新包 Bundle ID 不匹配（期望 {running_bundle_id}，实际 {staged_bundle_id}），已拒绝安装"
                ));
            }

            let verify_out = Command::new("codesign")
                .args(["--verify", "--deep", "--strict"])
                .arg(&staged_app_path)
                .output();
            match verify_out {
                Ok(out) if out.status.success() => {}
                Ok(out) => {
                    let stderr = String::from_utf8_lossy(&out.stderr).trim().to_string();
                    return cleanup_and_err(format!("更新包代码签名校验失败：{stderr}"));
                }
                Err(e) => {
                    return cleanup_and_err(format!("无法执行 codesign 校验：{e}"));
                }
            }

            let (running_team, running_auth) = extract_codesign_identity(&target_bundle_path);
            let (staged_team, staged_auth) = extract_codesign_identity(&staged_app_path);

            if let Some(ref req_team) = running_team {
                if staged_team.as_deref() != Some(req_team.as_str()) {
                    return cleanup_and_err(format!(
                        "更新包签名团队 ID 不匹配（期望 {req_team}，实际 {}），已拒绝安装",
                        staged_team.as_deref().unwrap_or("无")
                    ));
                }
            } else if let Some(ref req_auth) = running_auth {
                if staged_auth.as_deref() != Some(req_auth.as_str()) {
                    return cleanup_and_err(format!(
                        "更新包签名证书不匹配（期望 {req_auth}，实际 {}），已拒绝安装",
                        staged_auth.as_deref().unwrap_or("无")
                    ));
                }
            }

            let target_version = staged_meta.short_version.unwrap_or_default();
            let target_build = staged_meta
                .bundle_version
                .as_deref()
                .and_then(|s| s.parse::<u64>().ok())
                .unwrap_or(0);
            let executable_name = staged_meta
                .executable
                .unwrap_or_else(|| "homeroll-desktop".to_string());

            if verify_hidden() && !hidden_fixture::valid_upgrade(&staged_app_path, &executable_name) {
                return cleanup_and_err("更新包无法在隔离后台验证模式中启动".into());
            }

            Ok(StagedInstall {
                staged_app_path,
                target_bundle_path,
                staging_dir,
                target_version,
                target_build,
                executable_name,
            })
        })
        .await
        .map_err(|e| format!("stage_update_install task join error: {e}"))??;

        let response = serde_json::json!({
            "ok": true,
            "mode": mode,
            "target_version": staged.target_version,
            "target_build": staged.target_build,
            "staged_app_path": staged.staged_app_path.to_string_lossy()
        });

        // Clean up any prior staged directory before replacing
        if let Ok(mut guard) = state.0.lock() {
            if let Some(prev) = guard.take() {
                if prev.staging_dir != staged.staging_dir {
                    let _ = std::fs::remove_dir_all(&prev.staging_dir);
                }
            }
            if mode == "on_quit" {
                *guard = Some(staged);
                return Ok(response);
            }
        }

        // mode == "restart"
        spawn_bundle_swapper(&staged, true)?;
        let app_for_exit = app.clone();
        std::thread::spawn(move || {
            std::thread::sleep(Duration::from_millis(150));
            app_for_exit.exit(0);
        });
        Ok(response)
    }

    #[cfg(not(target_os = "macos"))]
    {
        let _ = (app, state, artifact_path, mode);
        Err("原位签名应用包升级目前仅在 macOS 上支持".to_string())
    }
}

#[tauri::command]
fn cancel_install_on_quit(state: tauri::State<'_, PendingUpdateInstall>) -> Result<serde_json::Value, String> {
    if let Ok(mut guard) = state.0.lock() {
        if let Some(prev) = guard.take() {
            let _ = std::fs::remove_dir_all(&prev.staging_dir);
        }
    }
    Ok(serde_json::json!({ "ok": true }))
}

#[tauri::command]
fn ensure_core_running(
    app: tauri::AppHandle,
    state: tauri::State<'_, ManagedCore>,
) -> Result<bool, String> {
    if core_is_reachable() {
        return Ok(true);
    }
    start_core_if_needed(&app, &state)?;
    for _ in 0..25 {
        if core_is_reachable() {
            return Ok(true);
        }
        std::thread::sleep(Duration::from_millis(120));
    }
    Err("本地引擎 homeroll-core 未响应，请稍后重试。".to_string())
}

fn require_fixture_hidden(window: &WebviewWindow) -> Result<(), String> {
    if verify_hidden()
        && (window.is_visible().map_err(|e| e.to_string())?
            || window.is_focused().map_err(|e| e.to_string())?)
    {
        return Err("verification window became visible or focused".into());
    }
    Ok(())
}

#[tauri::command]
fn resize_window(window: WebviewWindow, width: f64, height: f64) -> Result<(), String> {
    if width < 640.0 || height < 420.0 {
        return Err("window size below minimum".to_string());
    }
    require_fixture_hidden(&window)?;
    window
        .set_size(Size::Logical(LogicalSize { width, height }))
        .map_err(|e| e.to_string())?;
    require_fixture_hidden(&window)
}

#[tauri::command]
async fn capture_window(window: WebviewWindow) -> Result<CapturePayload, String> {
    #[cfg(target_os = "macos")]
    {
        let ts = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .map(|d| d.as_millis())
            .unwrap_or(0);
        let out_path = if verify_hidden() {
            std::env::var("HOME").map(|p| format!("{p}/rollmori-capture-{ts}.png"))
                .map_err(|e| e.to_string())?
        } else {
            format!("/tmp/rollmori-capture-{ts}.png")
        };
        let path_clone = out_path.clone();
        let (width, height) = tauri::async_runtime::spawn_blocking(move || {
            require_fixture_hidden(&window)?;
            let size = macos_capture::snapshot_webview(&window, &path_clone)?;
            require_fixture_hidden(&window)?;
            Ok::<_, String>(size)
        })
        .await
        .map_err(|e| format!("capture task join error: {e}"))??;

        let data = std::fs::read(&out_path).map_err(|e| format!("read capture png: {e}"))?;
        let bytes = data.len();
        let b64 = BASE64.encode(&data);
        Ok(CapturePayload {
            path: out_path,
            width,
            height,
            bytes,
            base64: b64,
        })
    }

    #[cfg(not(target_os = "macos"))]
    {
        let _ = window;
        Err("in-process zero-permission capture_window is currently implemented on macOS".to_string())
    }
}

#[tauri::command]
fn apple_photos_status() -> serde_json::Value {
    #[cfg(target_os = "macos")]
    {
        serde_json::json!({
            "platform": "macos",
            "authorizationStatus": macos_capture::photos_status()
        })
    }
    #[cfg(not(target_os = "macos"))]
    {
        serde_json::json!({
            "platform": std::env::consts::OS,
            "authorizationStatus": "unsupported_platform"
        })
    }
}

#[tauri::command]
fn open_photos_privacy_settings() -> Result<(), String> {
    #[cfg(target_os = "macos")]
    {
        macos_capture::open_photos_settings();
        Ok(())
    }
    #[cfg(not(target_os = "macos"))]
    {
        Err("only available on macOS".to_string())
    }
}

#[tauri::command]
fn open_privacy_settings(pane: String) -> Result<(), String> {
    #[cfg(target_os = "macos")]
    {
        let allowed = match pane.as_str() {
            "Privacy_Photos" | "Privacy_AllFiles" | "Privacy_FilesAndFolders" => pane.as_str(),
            _ => "Privacy_Photos",
        };
        macos_capture::open_privacy_pane(allowed);
        Ok(())
    }
    #[cfg(not(target_os = "macos"))]
    {
        let _ = pane;
        Err("only available on macOS".to_string())
    }
}

#[tauri::command]
async fn apple_photos_request_auth() -> Result<String, String> {
    #[cfg(target_os = "macos")]
    {
        tauri::async_runtime::spawn_blocking(macos_capture::request_photos_auth)
            .await
            .map_err(|e| format!("auth task join error: {e}"))?
    }
    #[cfg(not(target_os = "macos"))]
    {
        Ok("unsupported_platform".to_string())
    }
}

#[tauri::command]
async fn check_permissions() -> Result<serde_json::Value, String> {
    // Opening a protected directory may wait for a macOS privacy decision.
    // Keep the WebView responsive and avoid queuing more probes on each focus.
    static PROBE: Mutex<()> = Mutex::new(());
    tauri::async_runtime::spawn_blocking(|| {
        let _guard = PROBE.try_lock().map_err(|_| "正在检查文件访问权限")?;
        Ok(permission_report())
    })
    .await
    .map_err(|err| format!("权限检查任务失败：{err}"))?
}

fn permission_report() -> serde_json::Value {
    let home = std::env::var("HOME").unwrap_or_default();
    let dir_readable = |p: PathBuf| std::fs::read_dir(p).is_ok();
    let pictures_readable = !home.is_empty() && dir_readable(PathBuf::from(&home).join("Pictures"));
    let desktop_readable = !home.is_empty() && dir_readable(PathBuf::from(&home).join("Desktop"));
    let downloads_readable =
        !home.is_empty() && dir_readable(PathBuf::from(&home).join("Downloads"));
    #[cfg(target_os = "macos")]
    let (photos_status, volumes_readable) = (
        macos_capture::photos_status(),
        dir_readable(PathBuf::from("/Volumes")),
    );
    #[cfg(not(target_os = "macos"))]
    let (photos_status, volumes_readable) = ("unsupported_platform".to_string(), true);

    let hostname = Command::new("scutil")
        .args(["--get", "ComputerName"])
        .output()
        .ok()
        .and_then(|o| {
            if o.status.success() {
                let s = String::from_utf8_lossy(&o.stdout).trim().to_string();
                if !s.is_empty() {
                    return Some(s);
                }
            }
            None
        })
        .unwrap_or_else(|| "My Mac".to_string());

    serde_json::json!({
        "platform": std::env::consts::OS,
        "photos_status": photos_status,
        "pictures_readable": pictures_readable,
        "desktop_readable": desktop_readable,
        "downloads_readable": downloads_readable,
        "volumes_readable": volumes_readable,
        "core_reachable": core_is_reachable(),
        "hostname": hostname
    })
}

#[tauri::command]
async fn apple_photos_authorize_and_list(limit: Option<i32>) -> Result<serde_json::Value, String> {
    #[cfg(target_os = "macos")]
    {
        let lim = limit.unwrap_or(2000);
        let raw_json =
            tauri::async_runtime::spawn_blocking(move || macos_capture::authorize_and_list(lim))
                .await
                .map_err(|e| format!("task join error: {e}"))??;
        let parsed: serde_json::Value =
            serde_json::from_str(&raw_json).map_err(|e| format!("parse PhotoKit json: {e}"))?;
        Ok(parsed)
    }
    #[cfg(not(target_os = "macos"))]
    {
        let _ = limit;
        Err("Apple Photos is only available on macOS".to_string())
    }
}

#[tauri::command]
async fn apple_photos_thumbnail(
    local_identifier: String,
    max_px: Option<i32>,
) -> Result<String, String> {
    #[cfg(target_os = "macos")]
    {
        let side = max_px.unwrap_or(480).clamp(160, 2400);
        let b64 = tauri::async_runtime::spawn_blocking(move || {
            macos_capture::thumbnail_b64(&local_identifier, side)
        })
        .await
        .map_err(|e| format!("task join error: {e}"))??;
        Ok(format!("data:image/jpeg;base64,{b64}"))
    }
    #[cfg(not(target_os = "macos"))]
    {
        let _ = (local_identifier, max_px);
        Err("only available on macOS".to_string())
    }
}

#[tauri::command]
async fn apple_photos_video_path(local_identifier: String) -> Result<String, String> {
    #[cfg(target_os = "macos")]
    {
        tauri::async_runtime::spawn_blocking(move || {
            macos_capture::video_path(&local_identifier)
        })
        .await
        .map_err(|e| format!("video task join error: {e}"))?
    }
    #[cfg(not(target_os = "macos"))]
    {
        let _ = local_identifier;
        Err("Apple Photos video playback is only available on macOS".to_string())
    }
}

// Mirror the fixed-width, credentials-free snapshot in yike_picker.m.
#[repr(C)]
#[derive(Default, serde::Serialize)]
struct YikePickerProgress {
    open: bool,
    saved: u64,
    pending: u64,
    failed: u64,
}

#[tauri::command]
fn yike_picker_progress() -> YikePickerProgress {
    #[cfg(target_os = "macos")]
    {
        unsafe { macos_capture::homeroll_yike_picker_progress() }
    }
    #[cfg(not(target_os = "macos"))]
    {
        YikePickerProgress::default()
    }
}

#[tauri::command]
fn yike_session_status() -> YikeSessionStatus {
    // A hidden capture has no access to the real defaults or WebKit profiles.
    if verify_hidden() {
        let example = std::env::var("HOMEROLL_FIXTURE_YIKE").as_deref() == Ok("remembered");
        return YikeSessionStatus { supported: example, remember: example };
    }
    #[cfg(target_os = "macos")]
    {
        macos_capture::yike_session_status()
    }
    #[cfg(not(target_os = "macos"))]
    {
        YikeSessionStatus {
            supported: false,
            remember: false,
        }
    }
}

#[derive(serde::Serialize)]
struct YikeSessionStatus {
    supported: bool,
    remember: bool,
}

#[tauri::command]
async fn yike_forget_session(confirm: bool) -> Result<(), String> {
    #[cfg(target_os = "macos")]
    {
        tauri::async_runtime::spawn_blocking(move || macos_capture::yike_forget_session(confirm))
            .await
            .map_err(|e| format!("session task join error: {e}"))?
    }
    #[cfg(not(target_os = "macos"))]
    {
        let _ = confirm;
        Err("一刻相册登录仅支持 macOS".to_string())
    }
}

#[tauri::command]
async fn yike_picker(remember: Option<bool>) -> Result<String, String> {
    #[cfg(target_os = "macos")]
    {
        tauri::async_runtime::spawn_blocking(move || {
            macos_capture::yike_picker(remember.unwrap_or(false))
        })
        .await
        .map_err(|e| format!("picker task join error: {e}"))?
    }
    #[cfg(not(target_os = "macos"))]
    {
        let _ = remember;
        Err("一刻相册在线选图暂仅支持 macOS".to_string())
    }
}

#[tauri::command]
async fn pick_folders(
    allow_multiple: Option<bool>,
    allow_create: Option<bool>,
    message: Option<String>,
) -> Result<Vec<String>, String> {
    #[cfg(target_os = "macos")]
    {
        let multi = allow_multiple.unwrap_or(false);
        let create = allow_create.unwrap_or(false);
        let msg = message.unwrap_or_default();
        tauri::async_runtime::spawn_blocking(move || {
            macos_capture::pick_folders(multi, create, &msg)
        })
        .await
        .map_err(|e| format!("picker task join error: {e}"))?
    }
    #[cfg(not(target_os = "macos"))]
    {
        let _ = (allow_multiple, allow_create, message);
        Err("native folder picker is currently implemented on macOS".to_string())
    }
}

// Keep the native items alive so language changes preserve keyboard shortcuts,
// the existing updater action and all system-provided menu items.
struct AppMenuItems<R: tauri::Runtime> {
    check_updates: MenuItem<R>,
    edit: Submenu<R>,
    view: Submenu<R>,
    commands: [MenuItem<R>; 4],
    window: Submenu<R>,
}

const MENU_ZH: [&str; 4] = ["检查更新…", "编辑", "显示", "窗口"];
const COMMANDS_ZH: [&str; 4] = ["命令面板…", "放大字体", "缩小字体", "重置字体大小"];
const COMMANDS_EN: [&str; 4] = [
    "Command Palette…",
    "Increase Font Size",
    "Decrease Font Size",
    "Reset Font Size",
];
const MENU_EN: [&str; 4] = ["Check for Updates…", "Edit", "View", "Window"];

#[tauri::command]
fn set_ui_preferences<R: tauri::Runtime>(
    app: tauri::AppHandle<R>,
    language: String,
    theme: String,
) -> Result<(), String> {
    let ([updates, edit, view, window], labels) = match language.as_str() {
        "zh-CN" => (MENU_ZH, COMMANDS_ZH),
        "en" => (MENU_EN, COMMANDS_EN),
        _ => return Err("Unsupported UI language".into()),
    };
    let appearance = match theme.as_str() {
        "system" => None,
        "light" => Some(tauri::Theme::Light),
        "dark" => Some(tauri::Theme::Dark),
        _ => return Err("Unsupported UI theme".into()),
    };

    // Tauri clears the native appearance override when passed None.
    app.set_theme(appearance);
    let items = app
        .try_state::<AppMenuItems<R>>()
        .ok_or("Application menu unavailable")?;
    items.check_updates.set_text(updates).map_err(|e| e.to_string())?;
    items.edit.set_text(edit).map_err(|e| e.to_string())?;
    items.view.set_text(view).map_err(|e| e.to_string())?;
    for (item, label) in items.commands.iter().zip(labels) {
        item.set_text(label).map_err(|e| e.to_string())?;
    }
    items.window.set_text(window).map_err(|e| e.to_string())
}

fn build_app_menu<R: tauri::Runtime>(app: &tauri::App<R>) -> tauri::Result<Menu<R>> {
    let [updates, edit, view, window] = MENU_ZH;
    let app_name = app
        .config()
        .product_name
        .clone()
        .unwrap_or_else(|| "RollMori".to_string());

    let check_updates = MenuItem::with_id(
        app,
        "check-for-updates",
        updates,
        true,
        None::<&str>,
    )?;

    let app_submenu = Submenu::with_items(
        app,
        app_name,
        true,
        &[
            &PredefinedMenuItem::about(app, None, None)?,
            &check_updates,
            &PredefinedMenuItem::separator(app)?,
            &PredefinedMenuItem::services(app, None)?,
            &PredefinedMenuItem::separator(app)?,
            &PredefinedMenuItem::hide(app, None)?,
            &PredefinedMenuItem::hide_others(app, None)?,
            &PredefinedMenuItem::show_all(app, None)?,
            &PredefinedMenuItem::separator(app)?,
            &PredefinedMenuItem::quit(app, None)?,
        ],
    )?;

    let edit_submenu = Submenu::with_items(
        app,
        edit,
        true,
        &[
            &PredefinedMenuItem::undo(app, None)?,
            &PredefinedMenuItem::redo(app, None)?,
            &PredefinedMenuItem::separator(app)?,
            &PredefinedMenuItem::cut(app, None)?,
            &PredefinedMenuItem::copy(app, None)?,
            &PredefinedMenuItem::paste(app, None)?,
            &PredefinedMenuItem::select_all(app, None)?,
        ],
    )?;

    // Native menu accelerators consume the key equivalent. Unmatched variants
    // (such as Shift+=) fall through to the WebView shortcut resolver.
    let [palette, bigger, smaller, reset] = COMMANDS_ZH;
    let commands = [
        MenuItem::with_id(app, "command_palette", palette, true, Some("CmdOrCtrl+Shift+P"))?,
        MenuItem::with_id(app, "zoom_in", bigger, true, Some("CmdOrCtrl+Equal"))?,
        MenuItem::with_id(app, "zoom_out", smaller, true, Some("CmdOrCtrl+Minus"))?,
        MenuItem::with_id(app, "zoom_reset", reset, true, Some("CmdOrCtrl+0"))?,
    ];
    let view_submenu = Submenu::with_items(
        app,
        view,
        true,
        &[
            &commands[0],
            &PredefinedMenuItem::separator(app)?,
            &commands[1],
            &commands[2],
            &commands[3],
        ],
    )?;

    let window_submenu = Submenu::with_items(
        app,
        window,
        true,
        &[
            &PredefinedMenuItem::minimize(app, None)?,
            &PredefinedMenuItem::maximize(app, None)?,
            &PredefinedMenuItem::separator(app)?,
            &PredefinedMenuItem::close_window(app, None)?,
        ],
    )?;

    let menu = Menu::with_items(
        app,
        &[&app_submenu, &edit_submenu, &view_submenu, &window_submenu],
    )?;
    app.manage(AppMenuItems {
        check_updates,
        edit: edit_submenu,
        view: view_submenu,
        commands,
        window: window_submenu,
    });
    Ok(menu)
}

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    #[cfg(target_os = "macos")]
    if std::env::args_os().skip(1).eq(["--ollama-pull-helper"]) {
        ollama::pull_helper();
        return;
    }

    let context = tauri::generate_context!();
    let builder = tauri::Builder::default();
    #[cfg(target_os = "macos")]
    let (context, builder) = {
        let mut context = context;
        let hidden = hidden_fixture::configure(&mut context);
        (context, builder.activate_ignoring_other_apps(!hidden))
    };
    let builder = builder
        .manage(ManagedCore(Mutex::new(None)))
        .manage(PendingUpdateInstall(Mutex::new(None)))
        .setup(|app| {
            #[cfg(target_os = "macos")]
            if let Some(window) = app.get_webview_window("main") {
                // SAFETY: setup runs on the main thread and the window is alive.
                unsafe { macos_capture::homeroll_configure_window(window.ns_window()?) };
            }
            if let Ok(menu) = build_app_menu(app) {
                let _ = app.set_menu(menu);
            }
            #[cfg(target_os = "macos")]
            if verify_hidden() {
                hidden_fixture::watch_quit(app.handle().clone());
                return Ok(());
            }
            let _ = start_core_if_needed(app.handle(), &app.state::<ManagedCore>());
            if core_url().starts_with("http://") {
                desktop_session::start(&core_addr());
            }
            Ok(())
        })
        .on_menu_event(|app_handle, event| {
            let id = event.id().as_ref();
            if matches!(id, "command_palette" | "zoom_in" | "zoom_out" | "zoom_reset") {
                let _ = app_handle.emit("homeroll-command", id);
            } else if id == "check-for-updates" {
                let _ = app_handle.emit(
                    "homeroll://check-for-updates",
                    serde_json::json!({ "source": "menu" }),
                );
            }
        });

    // Do not expose permission, Keychain, file-picker or model commands to a fixture.
    let builder = if verify_hidden() {
        builder.invoke_handler(tauri::generate_handler![
            app_info,
            set_ui_preferences,
            stage_update_install,
            cancel_install_on_quit,
            ensure_core_running,
            resize_window,
            yike_session_status,
            yike_picker_progress,
            capture_window
        ])
    } else {
        builder.invoke_handler(tauri::generate_handler![
            app_info,
            s3_vault::s3_source_keys_save,
            s3_vault::s3_source_keys_load,
            s3_vault::s3_source_keys_delete,
            set_ui_preferences,
            stage_update_install,
            cancel_install_on_quit,
            ensure_core_running,
            ollama::ollama_runtime,
            ollama::ensure_ollama_runtime,
            resize_window,
            capture_window,
            apple_photos_status,
            apple_photos_request_auth,
            open_photos_privacy_settings,
            open_privacy_settings,
            check_permissions,
            apple_photos_authorize_and_list,
            apple_photos_thumbnail,
            apple_photos_video_path,
            yike_session_status,
            yike_picker_progress,
            yike_forget_session,
            yike_picker,
            pick_folders
        ])
    };
    let app = builder.build(context).expect("error while building RollMori desktop shell");
    #[cfg(target_os = "macos")]
    let app = {
        let mut app = app;
        if verify_hidden() {
            // Tao applies this when launching, before any window is created.
            app.set_activation_policy(tauri::ActivationPolicy::Prohibited);
        }
        app
    };

    app.run(|app_handle, event| {
        if let RunEvent::Exit = event {
            #[cfg(target_os = "macos")]
            {
                if let Ok(mut pending) = app_handle.state::<PendingUpdateInstall>().0.lock() {
                    if let Some(staged) = pending.take() {
                        let _ = spawn_bundle_swapper(&staged, false);
                    }
                }
            }
            // Core and Ollama can still be serving photo jobs after this window closes.
            // The next desktop session reconnects to their existing endpoints.
        }
    });
}
