#[tauri::command]
fn app_info() -> serde_json::Value {
    serde_json::json!({
        "name": "HomeRoll",
        "version": env!("CARGO_PKG_VERSION"),
        "core_url": std::env::var("HOMEROLL_CORE_URL").unwrap_or_else(|_| "http://127.0.0.1:47891".to_string())
    })
}

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    tauri::Builder::default()
        .invoke_handler(tauri::generate_handler![app_info])
        .run(tauri::generate_context!())
        .expect("error while running HomeRoll desktop shell");
}
