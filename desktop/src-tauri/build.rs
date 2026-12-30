use std::path::Path;

fn extract_json_scalar(json: &str, key: &str) -> Option<String> {
    let needle = format!("\"{key}\"");
    let key_pos = json.find(&needle)?;
    let after_key = &json[key_pos + needle.len()..];
    let colon_pos = after_key.find(':')?;
    let val_slice = after_key[colon_pos + 1..].trim_start();
    if let Some(rest) = val_slice.strip_prefix('"') {
        let end = rest.find('"')?;
        return Some(rest[..end].to_string());
    }
    let end = val_slice
        .find(|c: char| !c.is_ascii_alphanumeric() && c != '.' && c != '-' && c != '_')
        .unwrap_or(val_slice.len());
    let token = val_slice[..end].trim();
    if token.is_empty() {
        None
    } else {
        Some(token.to_string())
    }
}

fn emit_version_metadata() {
    let version_path = Path::new("../../version.json");
    println!("cargo:rerun-if-changed=../../version.json");

    let mut build_num = "9".to_string();
    let mut min_macos = "13.0".to_string();

    if let Ok(raw) = std::fs::read_to_string(version_path) {
        if let Some(b) = extract_json_scalar(&raw, "build") {
            if !b.is_empty() {
                build_num = b;
            }
        }
        if let Some(m) = extract_json_scalar(&raw, "min_macos") {
            if !m.is_empty() {
                min_macos = m;
            }
        }
    }

    println!("cargo:rustc-env=HOMEROLL_BUILD={build_num}");
    println!("cargo:rustc-env=HOMEROLL_MIN_MACOS={min_macos}");
}

fn main() {
    emit_version_metadata();

    #[cfg(target_os = "macos")]
    {
        println!("cargo:rerun-if-changed=src/yike_picker.m");
        println!("cargo:rerun-if-changed=src/capture_macos.m");
        println!("cargo:rerun-if-changed=src/apple_photos_macos.m");
        println!("cargo:rerun-if-changed=src/s3_keychain.m");
        cc::Build::new()
            .file("src/yike_picker.m")
            .file("src/capture_macos.m")
            .file("src/s3_keychain.m")
            .file("src/apple_photos_macos.m")
            .flag("-fobjc-arc")
            .compile("homeroll_macos_native");
        println!("cargo:rustc-link-lib=framework=Security");
        println!("cargo:rustc-link-lib=framework=AppKit");
        println!("cargo:rustc-link-lib=framework=WebKit");
        println!("cargo:rustc-link-lib=framework=Photos");
        println!("cargo:rustc-link-lib=framework=CoreLocation");
        println!("cargo:rustc-link-lib=framework=AVFoundation");
    }
    tauri_build::build()
}
