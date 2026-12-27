use std::net::TcpStream;
use std::path::PathBuf;
use std::process::{Child, Command, Stdio};
use std::sync::Mutex;
use std::time::Duration;
use tauri::{Manager, RunEvent};

struct ManagedCore(Mutex<Option<Child>>);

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
        .invoke_handler(tauri::generate_handler![app_info])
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
