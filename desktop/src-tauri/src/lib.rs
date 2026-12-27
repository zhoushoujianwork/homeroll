use base64::{engine::general_purpose::STANDARD as BASE64, Engine as _};
use std::net::TcpStream;
use std::path::PathBuf;
use std::process::{Child, Command, Stdio};
use std::sync::Mutex;
use std::time::{Duration, SystemTime, UNIX_EPOCH};
use tauri::{LogicalSize, Manager, RunEvent, Size, WebviewWindow};

struct ManagedCore(Mutex<Option<Child>>);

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

    pub fn snapshot_webview(window: &tauri::WebviewWindow, out_path: &str) -> Result<(i32, i32), String> {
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
        unsafe { CStr::from_ptr(ptr) }.to_string_lossy().into_owned()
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
        unsafe { homeroll_photos_thumbnail_b64(c_id.as_ptr(), max_px as c_int, ctx, string_trampoline) };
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

    pub fn pick_folders(allow_multiple: bool, allow_create: bool, message: &str) -> Result<Vec<String>, String> {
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
        let parsed: Vec<String> =
            serde_json::from_str(&raw_json).map_err(|e| format!("parse picked folders json: {e}"))?;
        Ok(parsed)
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

fn core_is_reachable() -> bool {
    TcpStream::connect_timeout(
        &"127.0.0.1:47891".parse().unwrap(),
        Duration::from_millis(200),
    )
    .is_ok()
}

fn spawn_core_if_needed() -> Option<Child> {
    if core_is_reachable() {
        return None;
    }
    let bin = resolve_core_binary()?;
    Command::new(bin)
        .args(["serve", "--addr", "127.0.0.1:47891"])
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null())
        .spawn()
        .ok()
}

#[tauri::command]
fn app_info() -> serde_json::Value {
    serde_json::json!({
        "name": "HomeRoll",
        "version": env!("CARGO_PKG_VERSION"),
        "core_url": std::env::var("HOMEROLL_CORE_URL").unwrap_or_else(|_| "http://127.0.0.1:47891".to_string()),
        "core_reachable": core_is_reachable()
    })
}

#[tauri::command]
fn ensure_core_running(state: tauri::State<'_, ManagedCore>) -> Result<bool, String> {
    if core_is_reachable() {
        return Ok(true);
    }
    if let Some(child) = spawn_core_if_needed() {
        if let Ok(mut guard) = state.0.lock() {
            if let Some(mut prev) = guard.take() {
                let _ = prev.kill();
                let _ = prev.wait();
            }
            *guard = Some(child);
        }
    }
    for _ in 0..25 {
        if core_is_reachable() {
            return Ok(true);
        }
        std::thread::sleep(Duration::from_millis(120));
    }
    Err("本地引擎 homeroll-core 未响应，请检查 ~/.local/bin/homeroll-core 是否存在".to_string())
}

#[tauri::command]
fn resize_window(window: WebviewWindow, width: f64, height: f64) -> Result<(), String> {
    if width < 640.0 || height < 420.0 {
        return Err("window size below minimum".to_string());
    }
    window
        .set_size(Size::Logical(LogicalSize { width, height }))
        .map_err(|e| e.to_string())
}

#[tauri::command]
async fn capture_window(window: WebviewWindow) -> Result<CapturePayload, String> {
    #[cfg(target_os = "macos")]
    {
        let ts = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .map(|d| d.as_millis())
            .unwrap_or(0);
        let out_path = format!("/tmp/homeroll-capture-{ts}.png");
        let path_clone = out_path.clone();
        let (width, height) = tauri::async_runtime::spawn_blocking(move || {
            macos_capture::snapshot_webview(&window, &path_clone)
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
fn check_permissions() -> serde_json::Value {
    let home = std::env::var("HOME").unwrap_or_default();
    let dir_readable = |p: PathBuf| std::fs::read_dir(p).is_ok();
    let pictures_readable = !home.is_empty() && dir_readable(PathBuf::from(&home).join("Pictures"));
    let desktop_readable = !home.is_empty() && dir_readable(PathBuf::from(&home).join("Desktop"));
    let downloads_readable = !home.is_empty() && dir_readable(PathBuf::from(&home).join("Downloads"));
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
        let raw_json = tauri::async_runtime::spawn_blocking(move || macos_capture::authorize_and_list(lim))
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
async fn apple_photos_thumbnail(local_identifier: String, max_px: Option<i32>) -> Result<String, String> {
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

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    let app = tauri::Builder::default()
        .manage(ManagedCore(Mutex::new(None)))
        .setup(|app| {
            if let Some(child) = spawn_core_if_needed() {
                if let Ok(mut guard) = app.state::<ManagedCore>().0.lock() {
                    *guard = Some(child);
                }
            }
            Ok(())
        })
        .invoke_handler(tauri::generate_handler![
            app_info,
            ensure_core_running,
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
            pick_folders
        ])
        .build(tauri::generate_context!())
        .expect("error while building HomeRoll desktop shell");

    app.run(|app_handle, event| {
        if let RunEvent::Exit = event {
            if let Ok(mut guard) = app_handle.state::<ManagedCore>().0.lock() {
                if let Some(mut child) = guard.take() {
                    let _ = child.kill();
                    let _ = child.wait();
                }
            }
        }
    });
}
