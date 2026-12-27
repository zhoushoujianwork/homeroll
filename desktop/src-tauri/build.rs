fn main() {
    #[cfg(target_os = "macos")]
    {
        println!("cargo:rerun-if-changed=src/capture_macos.m");
        cc::Build::new()
            .file("src/capture_macos.m")
            .flag("-fobjc-arc")
            .compile("homeroll_capture_macos");
        println!("cargo:rustc-link-lib=framework=AppKit");
        println!("cargo:rustc-link-lib=framework=WebKit");
    }
    tauri_build::build()
}
