use super::executable;
use std::ffi::CString;
use std::fs;
use std::io::{self, BufRead, BufReader, Read, Write};
use std::os::unix::{ffi::OsStrExt, fs::DirBuilderExt};
use std::path::{Path, PathBuf};
use std::process::{Child, Command, Stdio};

pub(super) const CLI: &str = "Contents/Resources/ollama";
const RELEASE: &str = "https://ollama.com/download/Ollama-darwin.zip";
const REQUIREMENT: &str = r#"-R=anchor apple generic and identifier "com.electron.ollama" and certificate leaf[subject.OU] = "3MU9H2V9Y9" and certificate 1[field.1.2.840.113635.100.6.2.6] exists and certificate leaf[field.1.2.840.113635.100.6.1.13] exists"#;

pub(super) fn destination(home: Option<PathBuf>) -> Option<PathBuf> {
    let app = home?.join("Applications/Ollama.app");
    if app.symlink_metadata().is_ok() {
        return None;
    }
    let version = Command::new("/usr/bin/sw_vers")
        .arg("-productVersion")
        .output()
        .ok()?;
    let major = std::str::from_utf8(&version.stdout)
        .ok()?
        .split('.')
        .next()?
        .parse::<u32>()
        .ok()?;
    (major >= 14).then_some(app)
}

// GUI apps do not inherit shell aliases. Ollama's Go client ignores ALL_PROXY.
pub(super) fn use_system_proxy(cmd: &mut Command) -> bool {
    if ["HTTPS_PROXY", "https_proxy"]
        .iter()
        .any(|k| std::env::var_os(k).is_some_and(|s| !s.is_empty()))
    {
        return true;
    }
    let Ok(output) = Command::new("/usr/sbin/scutil").arg("--proxy").output() else {
        return false;
    };
    if let Some(url) = https_proxy(&String::from_utf8_lossy(&output.stdout)) {
        cmd.env("HTTPS_PROXY", url);
        return true;
    }
    false
}

fn https_proxy(proxy: &str) -> Option<String> {
    let value = |key: &str| proxy.lines().find_map(|line| line.trim().strip_prefix(key));
    let host = value("HTTPSProxy : ")?;
    let port = value("HTTPSPort : ")?.parse::<u16>().ok()?;
    if value("HTTPSEnable : ") != Some("1")
        || port == 0
        || host.is_empty()
        || !host
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || b".-".contains(&b))
    {
        return None;
    }
    Some(format!("http://{host}:{port}"))
}

// No Tauri window or model argument. Only the core owns the confirmed pull.
pub(crate) fn pull_helper() {
    let Some(cli) = super::find_cli() else {
        return;
    };
    let mut cmd = Command::new(cli);
    if !use_system_proxy(&mut cmd) {
        return;
    }
    if let Ok(child) = cmd
        .arg("serve")
        .env_remove("HOMEROLL_OLLAMA_HELPER")
        .env("OLLAMA_HOST", "127.0.0.1:0")
        .env("OLLAMA_NOPRUNE", "1")
        .env("OLLAMA_NO_CLOUD", "1")
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::piped())
        .spawn()
    {
        supervise(child, io::stdin(), io::stdout());
    }
}

// Ollama binds port zero itself. Never forward logs (they may contain signed URLs).
fn report_port(stderr: impl Read, mut out: impl Write) -> io::Result<()> {
    let mut logs = BufReader::new(stderr);
    for line in logs.by_ref().take(256 * 1024).lines() {
        let line = line?;
        let Some((_, address)) = line.split_once("Listening on 127.0.0.1:") else {
            continue;
        };
        let Some((port, _)) = address.split_once(" (version ") else {
            continue;
        };
        if let Ok(port @ 1..=u16::MAX) = port.parse::<u16>() {
            writeln!(out, "{port}")?;
            out.flush()?;
            io::copy(&mut logs, &mut io::sink())?;
            break;
        }
    }
    Ok(())
}

// The core holds stdin open for the pull. Reap our child even if the core
// exits while the server is still starting or the server closes stderr first.
fn supervise(
    mut child: Child,
    mut control: impl Read + Send + 'static,
    out: impl Write + Send + 'static,
) {
    let (stop, stopped) = std::sync::mpsc::channel();
    let eof = stop.clone();
    std::thread::spawn(move || {
        let _ = control.read(&mut [0]);
        let _ = eof.send(());
    });
    let logs = child.stderr.take().unwrap();
    std::thread::spawn(move || {
        let _ = report_port(logs, out);
        let _ = stop.send(());
    });
    let _ = stopped.recv();
    let _ = child.kill();
    let _ = child.wait();
}

struct Staging(PathBuf);
impl Staging {
    fn new(parent: &Path) -> std::io::Result<Self> {
        let id = std::time::SystemTime::now()
            .duration_since(std::time::UNIX_EPOCH)
            .unwrap_or_default()
            .as_nanos();
        let path = parent.join(format!(".homeroll-ollama-{id}"));
        fs::DirBuilder::new().mode(0o700).create(&path)?;
        Ok(Self(path))
    }
}

impl Drop for Staging {
    fn drop(&mut self) {
        let _ = fs::remove_dir_all(&self.0);
    }
}

fn checked(cmd: &mut Command, failure: &str) -> Result<(), String> {
    let result = cmd.output().map_err(|e| format!("{failure}：{e}"))?;
    if !result.status.success() {
        return Err(failure.into());
    }
    Ok(())
}

fn verify(bundle: &Path) -> Result<(), String> {
    let cli = bundle.join(CLI);
    if !bundle.symlink_metadata().is_ok_and(|m| m.is_dir())
        || !executable(&cli)
        || !cli
            .canonicalize()
            .is_ok_and(|p| bundle.canonicalize().is_ok_and(|root| p.starts_with(root)))
    {
        return Err("Ollama 安装包结构无效".into());
    }
    checked(
        Command::new("/usr/bin/codesign")
            .args(["--verify", "--deep", "--strict", REQUIREMENT])
            .arg(bundle),
        "Ollama 开发者签名校验失败，已取消安装",
    )?;
    checked(
        Command::new("/usr/sbin/spctl")
            .args(["--assess", "--type", "execute"])
            .arg(bundle),
        "Ollama 安装包未通过 macOS 安全评估，已取消安装",
    )
}

fn publish(bundle: &Path, dest: &Path) -> Result<(), String> {
    let path = |p: &Path| CString::new(p.as_os_str().as_bytes()).map_err(|_| "安装路径无效");
    let (from, to) = (path(bundle)?, path(dest)?);
    // SAFETY: both paths are live NUL-terminated strings. RENAME_EXCL never
    // replaces a concurrently installed app, empty directory or broken link.
    if unsafe { libc::renamex_np(from.as_ptr(), to.as_ptr(), libc::RENAME_EXCL) } != 0 {
        return Err(format!(
            "无法安装到 ~/Applications/Ollama.app：{}",
            std::io::Error::last_os_error()
        ));
    }
    Ok(())
}

pub(super) fn install(home: Option<PathBuf>) -> Result<PathBuf, String> {
    let dest = destination(home)
        .ok_or("自动安装需要 macOS 14 或更高版本，且 ~/Applications/Ollama.app 尚不存在")?;
    let parent = dest.parent().ok_or("无法定位用户应用程序目录")?;
    fs::create_dir_all(parent).map_err(|e| format!("创建用户应用程序目录失败：{e}"))?;
    let staging = Staging::new(parent).map_err(|e| format!("创建临时安装目录失败：{e}"))?;
    let archive = staging.0.join("Ollama.zip");
    let mut curl = Command::new("/usr/bin/curl");
    use_system_proxy(&mut curl);
    checked(
        curl.args([
            "--disable",
            "-fsSL",
            "--proto",
            "=https",
            "--proto-redir",
            "=https",
            "--connect-timeout",
            "20",
            "--max-time",
            "900",
            "--max-redirs",
            "8",
            "--max-filesize",
            "536870912",
            "--output",
        ])
        .arg(&archive)
        .arg(RELEASE),
        "下载 Ollama 失败，请检查网络和剩余空间后重试",
    )?;

    // macOS bsdtar blocks '..' and symlink traversal by default (never use -P).
    checked(
        Command::new("/usr/bin/tar")
            .args([
                "--no-same-owner",
                "--no-same-permissions",
                "--no-mac-metadata",
                "--no-xattrs",
                "--no-acls",
                "--no-fflags",
                "-xf",
            ])
            .arg(&archive)
            .arg("-C")
            .arg(&staging.0)
            .arg("Ollama.app"),
        "解压 Ollama 失败，请检查剩余空间",
    )?;
    let bundle = staging.0.join("Ollama.app");
    verify(&bundle)?;
    publish(&bundle, &dest)?;
    Ok(dest.join(CLI))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn requires_enabled_https_proxy() {
        let valid = "  HTTPSEnable : 1\n  HTTPSProxy : 127.0.0.1\n  HTTPSPort : 7890\n";
        assert_eq!(https_proxy(valid).as_deref(), Some("http://127.0.0.1:7890"));
        assert_eq!(https_proxy(&valid.replace("Enable : 1", "Enable : 0")), None);
        assert_eq!(https_proxy(&valid.replace("7890", "0")), None);
        assert_eq!(https_proxy(&valid.replace("127.0.0.1", "host/path")), None);
    }

    #[test]
    fn only_reports_first_loopback_port() {
        let logs = b"private log\nListening on 0.0.0.0:2345 (version x)\n\
                     Listening on 127.0.0.1:0 (version x)\nListening on 127.0.0.1:65536 (version x)\n\
                     msg=\"Listening on 127.0.0.1:60123 (version 0.40.26)\"\n\
                     Listening on 127.0.0.1:60124 (version x)\nmore private logs\n";
        let mut out = vec![];
        report_port(&logs[..], &mut out).unwrap();
        assert_eq!(out, b"60123\n");
    }

    #[test]
    fn closed_pipe_reaps_child_before_and_after_startup() {
        use std::os::unix::net::UnixStream;
        use std::time::Duration;

        for announce in [false, true] {
            let mut cmd = Command::new("/bin/sh");
            if announce {
                cmd.args([
                    "-c",
                    "echo 'Listening on 127.0.0.1:61234 (version mock)' >&2; exec /bin/sleep 5",
                ]);
            } else {
                cmd.args(["-c", "exec /bin/sleep 5"]);
            }
            let child = cmd.stderr(Stdio::piped()).spawn().unwrap();
            let pid = child.id() as i32;
            let (owner, control) = UnixStream::pair().unwrap();
            let (mut port, output) = UnixStream::pair().unwrap();
            let worker = std::thread::spawn(move || supervise(child, control, output));
            if announce {
                port.set_read_timeout(Some(Duration::from_secs(2))).unwrap();
                let mut line = [0; 6];
                port.read_exact(&mut line).unwrap();
                assert_eq!(&line, b"61234\n");
            }
            drop(owner);
            worker.join().unwrap();
            // SAFETY: waitpid accepts a null status pointer and this PID belongs to the mock.
            let waited = unsafe { libc::waitpid(pid, std::ptr::null_mut(), libc::WNOHANG) };
            assert_eq!(waited, -1);
            assert_eq!(io::Error::last_os_error().raw_os_error(), Some(libc::ECHILD));
        }
    }

    #[test]
    #[ignore = "downloads the official Ollama release (~242 MB) into a temporary home"]
    fn install_official_release() {
        let home = Staging::new(Path::new("/tmp")).unwrap();
        let cli = install(Some(home.0.clone())).unwrap();
        assert_eq!(cli, home.0.join("Applications/Ollama.app").join(CLI));
        assert!(executable(&cli));
        assert!(destination(Some(home.0.clone())).is_none());
    }

    #[test]
    fn rejected_bundle_and_existing_dest_are_untouched() {
        let staging = Staging::new(Path::new("/tmp")).unwrap();
        let fake = staging.0.join("unsigned.app");
        let dest = staging.0.join("existing.app");
        fs::create_dir_all(fake.join(CLI).parent().unwrap()).unwrap();
        fs::copy("/usr/bin/true", fake.join(CLI)).unwrap();
        assert!(verify(&fake).is_err());
        fs::create_dir(&dest).unwrap();
        assert!(publish(&fake, &dest).is_err());
        assert!(fake.join(CLI).exists());
        assert!(dest.read_dir().unwrap().next().is_none());
        let absent = staging.0.join("new.app");
        publish(&fake, &absent).unwrap();
        assert!(absent.join(CLI).exists());
    }
}
