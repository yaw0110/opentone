use serde::Serialize;
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Mutex;
use tauri::{AppHandle, Manager, State};

#[cfg(not(mobile))]
mod desktop;
#[cfg(mobile)]
mod embedded;
#[cfg(target_os = "android")]
mod android_sys;

#[derive(Clone, Serialize)]
pub struct SidecarInfo {
    pub url: String,
    pub token: String,
    pub alive: bool,
}

pub(crate) struct SidecarState {
    pub(crate) info: Mutex<Option<SidecarInfo>>,
    #[cfg(not(mobile))]
    pub(crate) child: Mutex<Option<desktop::ChildHandle>>,
    pub(crate) restart_used: AtomicBool,
}

fn start_backend(app: &AppHandle, state: &SidecarState) -> Result<SidecarInfo, String> {
    #[cfg(mobile)]
    {
        let dir = app
            .path()
            .app_data_dir()
            .map_err(|e| format!("app_data_dir: {e}"))?;
        std::fs::create_dir_all(&dir).map_err(|e| format!("mkdir data: {e}"))?;
        let root = dir.to_string_lossy().to_string();
        let info = embedded::start(&root, &public_music_dir())?;
        *state.info.lock().unwrap() = Some(info.clone());
        Ok(info)
    }
    #[cfg(not(mobile))]
    {
        desktop::spawn_sidecar(app, state)
    }
}

#[cfg(mobile)]
fn public_music_dir() -> String {
    #[cfg(target_os = "android")]
    {
        return android_sys::public_music_dir();
    }
    #[cfg(not(target_os = "android"))]
    {
        String::new()
    }
}

#[tauri::command]
fn request_legacy_storage() -> Result<String, String> {
    #[cfg(target_os = "android")]
    {
        return android_sys::request_legacy_storage();
    }
    #[cfg(not(target_os = "android"))]
    {
        Ok("skipped".into())
    }
}

#[tauri::command]
fn scan_media_file(path: String) -> Result<(), String> {
    #[cfg(target_os = "android")]
    {
        return android_sys::scan_media_file(&path);
    }
    #[cfg(not(target_os = "android"))]
    {
        let _ = path;
        Ok(())
    }
}

fn stop_backend(state: &SidecarState) {
    state.restart_used.store(true, Ordering::SeqCst);
    #[cfg(mobile)]
    {
        embedded::stop();
        if let Some(info) = state.info.lock().unwrap().as_mut() {
            info.alive = false;
        }
    }
    #[cfg(not(mobile))]
    {
        desktop::kill_sidecar(state);
    }
}

#[tauri::command]
fn sidecar_info(state: State<'_, SidecarState>) -> Result<SidecarInfo, String> {
    state
        .info
        .lock()
        .unwrap()
        .clone()
        .ok_or_else(|| "sidecar not ready".into())
}

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    let mut builder = tauri::Builder::default();
    builder = builder.plugin(tauri_plugin_opener::init());
    builder = builder.plugin(tauri_plugin_dialog::init());
    builder = builder.plugin(tauri_plugin_notification::init());
    builder = builder.plugin(tauri_plugin_ot_media::init());
    // opentone:// links (the page listens: platform.ts onOpenUrl) and the clipboard it looks at for one
    builder = builder.plugin(tauri_plugin_deep_link::init());
    builder = builder.plugin(tauri_plugin_clipboard_manager::init());
    #[cfg(not(mobile))]
    {
        builder = builder.plugin(tauri_plugin_shell::init());
    }

    builder
        .manage(SidecarState {
            info: Mutex::new(None),
            #[cfg(not(mobile))]
            child: Mutex::new(None),
            restart_used: AtomicBool::new(false),
        })
        .setup(|app| {
            let handle = app.handle().clone();
            let state = app.state::<SidecarState>();
            match start_backend(&handle, &state) {
                Ok(info) => eprintln!("[sidecar] ready at {}", info.url),
                Err(e) => eprintln!("[sidecar] failed to start: {e}"),
            }
            #[cfg(not(mobile))]
            desktop::watch_child(handle);
            Ok(())
        })
        .invoke_handler(tauri::generate_handler![
            sidecar_info,
            request_legacy_storage,
            scan_media_file
        ])
        .build(tauri::generate_context!())
        .expect("error while building tauri application")
        .run(|app_handle, event| {
            if let tauri::RunEvent::Exit = event {
                if let Some(state) = app_handle.try_state::<SidecarState>() {
                    stop_backend(&state);
                }
            }
        });
}
