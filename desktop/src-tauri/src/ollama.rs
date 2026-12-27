//! Native bootstrap only. The core owns model discovery, installation and inference.
use std::path::{Path, PathBuf};
use std::process::{Child, Command, Stdio};
use std::sync::Mutex;

#[cfg(target_os = "macos")]
mod macos;
#[cfg(target_os = "macos")]
pub(crate) use macos::pull_helper;

#[derive(serde::Serialize)]
pub(crate) struct Runtime {
    installed: bool,
    can_install: bool,
    can_start: bool,
}

static BOOTSTRAP: Mutex<()> = Mutex::new(());
static OWNED_SERVER: Mutex<Option<Child>> = Mutex::new(None);

fn home() -> Option<PathBuf> {
    std::env::var_os("HOME")
        .map(PathBuf::from)
        .filter(|p| p.is_absolute())
}

fn executable(path: &Path) -> bool {
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        path.metadata()
            .is_ok_and(|m| m.is_file() && m.permissions().mode() & 0o111 != 0)
    }
    #[cfg(not(unix))]
    path.is_file()
}

// Never accept paths from the WebView or search a relative PATH entry.
fn find_cli() -> Option<PathBuf> {
    let mut paths: Vec<PathBuf> = Vec::new();
    #[cfg(target_os = "macos")]
    {
        paths.push(Path::new("/Applications/Ollama.app").join(macos::CLI));
        if let Some(home) = home() {
            paths.push(home.join("Applications/Ollama.app").join(macos::CLI));
        }
        paths.push("/opt/homebrew/bin/ollama".into());
    }
    #[cfg(unix)]
    {
        paths.extend(["/usr/local/bin/ollama".into(), "/usr/bin/ollama".into()]);
        if let Some(home) = home() {
            paths.push(home.join(".local/bin/ollama"));
        }
    }
    #[cfg(windows)]
    {
        if let Some(local) = std::env::var_os("LOCALAPPDATA") {
            paths.push(PathBuf::from(local).join("Programs/Ollama/ollama.exe"));
        }
        if let Some(programs) = std::env::var_os("ProgramFiles") {
            paths.push(PathBuf::from(programs).join("Ollama/ollama.exe"));
        }
    }
    paths.into_iter().find(|p| p.is_absolute() && executable(p))
}

#[tauri::command]
pub(crate) async fn ollama_runtime() -> Runtime {
    let installed = find_cli().is_some();
    #[cfg(target_os = "macos")]
    let can_install = !installed && macos::destination(home()).is_some();
    #[cfg(not(target_os = "macos"))]
    let can_install = false;
    Runtime {
        installed,
        can_install,
        can_start: installed,
    }
}

#[tauri::command]
pub(crate) async fn ensure_ollama_runtime(install: bool, confirm: bool) -> Result<Runtime, String> {
    if !confirm {
        return Err("请先确认安装或启动 Ollama".into());
    }
    tauri::async_runtime::spawn_blocking(move || {
        let _guard = BOOTSTRAP
            .try_lock()
            .map_err(|_| "正在准备 Ollama，请稍候")?;
        let cli = match find_cli() {
            Some(path) => path,
            None if !install => return Err("未检测到可用的 Ollama，请先安装".into()),
            #[cfg(target_os = "macos")]
            None => macos::install(home())?,
            #[cfg(not(target_os = "macos"))]
            None => return Err("此平台请先从官网安装 Ollama".into()),
        };
        start_server(&cli)
    })
    .await
    .map_err(|e| format!("准备 Ollama 失败：{e}"))??;
    Ok(ollama_runtime().await)
}

fn start_server(cli: &Path) -> Result<(), String> {
    let mut server = OWNED_SERVER
        .lock()
        .map_err(|_| "无法读取 Ollama 进程状态")?;
    if let Some(child) = server.as_mut() {
        if child.try_wait().map_err(|e| e.to_string())?.is_none() {
            return Ok(());
        }
    }
    // An independently launched instance belongs to the user.
    if std::net::TcpStream::connect_timeout(
        &"127.0.0.1:11434".parse().unwrap(),
        std::time::Duration::from_millis(200),
    )
    .is_ok()
    {
        return Ok(());
    }
    let mut command = Command::new(cli);
    #[cfg(target_os = "macos")]
    macos::use_system_proxy(&mut command);
    #[cfg(windows)]
    {
        use std::os::windows::process::CommandExt;
        command.creation_flags(0x08000000); // CREATE_NO_WINDOW
    }
    *server = Some(
        command
            .arg("serve")
            .env("OLLAMA_HOST", "127.0.0.1:11434")
            .env("OLLAMA_NO_CLOUD", "1")
            .stdin(Stdio::null())
            .stdout(Stdio::null())
            .stderr(Stdio::null())
            .spawn()
            .map_err(|e| format!("启动 Ollama 失败：{e}"))?,
    );
    Ok(())
}

pub(crate) fn stop_owned_server() {
    if let Ok(mut guard) = OWNED_SERVER.lock() {
        if let Some(mut child) = guard.take() {
            let _ = child.kill();
            let _ = child.wait();
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn runtime_probe_is_consistent_and_unconfirmed_work_is_refused() {
        tauri::async_runtime::block_on(async {
            let state = ollama_runtime().await;
            assert_eq!(state.installed, state.can_start);
            assert!(!state.can_install || !state.installed);
            for install in [true, false] {
                assert!(ensure_ollama_runtime(install, false).await.is_err());
            }
            assert!(OWNED_SERVER.lock().unwrap().is_none());
        });
    }
}
