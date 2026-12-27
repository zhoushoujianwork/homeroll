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
        .invoke_handler(tauri::generate_handler![app_info, resize_window, capture_window])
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
