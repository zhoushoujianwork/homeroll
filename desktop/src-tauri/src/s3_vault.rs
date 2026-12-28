//! Private S3 credentials. The frontend supplies archive.ts cloudKey, never a service name.
use serde::{Deserialize, Serialize};

#[derive(Deserialize, Serialize)]
#[serde(deny_unknown_fields)]
pub(crate) struct SourceKeys {
    access_key_id: String,
    secret_access_key: String,
}

enum Operation {
    Save(SourceKeys),
    Load,
    Delete,
}

#[cfg(target_os = "macos")]
fn perform(identifier: &str, destination: &str, op: Operation) -> Result<Option<SourceKeys>, String> {
    use std::ffi::{c_char, CStr, CString};
    extern "C" {
        fn hr_s3_save(service: *const c_char, destination: *const c_char, json: *const c_char) -> i32;
        fn hr_s3_load(service: *const c_char, destination: *const c_char, out: *mut *mut c_char) -> i32;
        fn hr_s3_delete(service: *const c_char, destination: *const c_char) -> i32;
    }
    let invalid = "Invalid object storage destination";
    if identifier.is_empty() || destination.len() > 16384 {
        return Err(invalid.into());
    }
    let profile: serde_json::Value = serde_json::from_str(destination).map_err(|_| invalid)?;
    for field in ["bucket", "endpoint", "region"] {
        if profile[field].as_str().unwrap_or_default().trim().is_empty() {
            return Err(invalid.into());
        }
    }
    if !profile["path_style"].is_boolean() || !profile["prefix"].is_string() {
        return Err(invalid.into());
    }
    let service = CString::new(format!("{identifier}.s3-source")).map_err(|_| invalid)?;
    let account = CString::new(destination).map_err(|_| invalid)?;
    let mut out = std::ptr::null_mut();
    // Each native function is synchronous. Input pointers remain valid for the call;
    // only a successful load transfers a strndup allocation to Rust.
    let status = match op {
        Operation::Save(keys) => {
            let bad = "Invalid object storage credentials";
            if keys.access_key_id.trim().is_empty() || keys.secret_access_key.trim().is_empty() {
                return Err(bad.into());
            }
            let json = CString::new(serde_json::to_vec(&keys).map_err(|_| bad)?).map_err(|_| bad)?;
            unsafe { hr_s3_save(service.as_ptr(), account.as_ptr(), json.as_ptr()) }
        }
        Operation::Load => unsafe { hr_s3_load(service.as_ptr(), account.as_ptr(), &mut out) },
        Operation::Delete => unsafe { hr_s3_delete(service.as_ptr(), account.as_ptr()) },
    };
    if status != 0 {
        return Err(format!("Keychain unavailable ({status})"));
    }
    if out.is_null() {
        return Ok(None);
    }
    let result = unsafe { serde_json::from_slice::<SourceKeys>(CStr::from_ptr(out).to_bytes()) };
    unsafe { libc::free(out.cast()) };
    result.map(Some).map_err(|_| "Invalid Keychain entry".into())
}

#[cfg(not(target_os = "macos"))]
fn perform(_: &str, _: &str, op: Operation) -> Result<Option<SourceKeys>, String> {
    if let Operation::Save(keys) = op {
        drop(keys);
    }
    Err("Secure credential storage unavailable on this platform".into())
}

async fn dispatch(
    app: tauri::AppHandle,
    destination: String,
    op: Operation,
) -> Result<Option<SourceKeys>, String> {
    let identifier = app.config().identifier.clone();
    tauri::async_runtime::spawn_blocking(move || perform(&identifier, &destination, op))
        .await
        .map_err(|_| "Keychain task failed".to_string())?
}

#[tauri::command]
pub(crate) async fn s3_source_keys_load(
    app: tauri::AppHandle,
    destination: String,
) -> Result<Option<SourceKeys>, String> {
    dispatch(app, destination, Operation::Load).await
}

#[tauri::command]
pub(crate) async fn s3_source_keys_save(
    app: tauri::AppHandle,
    destination: String,
    keys: SourceKeys,
) -> Result<(), String> {
    dispatch(app, destination, Operation::Save(keys)).await.map(|_| ())
}

#[tauri::command]
pub(crate) async fn s3_source_keys_delete(
    app: tauri::AppHandle,
    destination: String,
) -> Result<(), String> {
    dispatch(app, destination, Operation::Delete).await.map(|_| ())
}

#[cfg(all(test, target_os = "macos"))]
mod tests {
    use super::*;
    const DEST: &str = r#"{"endpoint":"https://example.invalid","bucket":"photos","prefix":"","region":"test","path_style":false}"#;
    #[test]
    fn invalid_destination_rejected() {
        for bad in ["", "{}", "unexpected", r#"{"bucket":"photos"}"#] {
            assert!(perform("com.homeroll.test", bad, Operation::Load).is_err());
        }
    }
    #[test]
    #[ignore = "uses a disposable entry in the local macOS Keychain"]
    fn roundtrip() {
        let id = format!("com.homeroll.test.{}", std::process::id());
        let run = |op| perform(&id, DEST, op).unwrap();
        assert!(run(Operation::Load).is_none());
        for value in ["one", "two"] {
            run(Operation::Save(SourceKeys {
                access_key_id: "synthetic".into(),
                secret_access_key: value.into(),
            }));
            assert!(run(Operation::Load).unwrap().secret_access_key == value);
        }
        assert!(perform(&format!("{id}.dev"), DEST, Operation::Load).unwrap().is_none());
        assert!(perform(&id, &DEST.replace("photos", "other"), Operation::Load).unwrap().is_none());
        run(Operation::Delete);
        assert!(run(Operation::Load).is_none());
        run(Operation::Delete);
    }
}
