fn main() {
    #[cfg(target_os = "macos")]
    {
        println!("cargo:rerun-if-changed=src/capture_macos.m");
        println!("cargo:rerun-if-changed=src/apple_photos_macos.m");
        cc::Build::new()
            .file("src/capture_macos.m")
            .file("src/apple_photos_macos.m")
            .flag("-fobjc-arc")
            .compile("homeroll_macos_native");
        println!("cargo:rustc-link-lib=framework=AppKit");
        println!("cargo:rustc-link-lib=framework=WebKit");
        println!("cargo:rustc-link-lib=framework=Photos");
        println!("cargo:rustc-link-lib=framework=AVFoundation");
    }
    tauri_build::build()
}
