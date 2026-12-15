use serde::Serialize;
use tauri::{AppHandle, Runtime, ipc::Channel, plugin::TauriPlugin};

#[cfg(target_os = "android")]
use tauri::{Manager, plugin::PluginHandle};

#[cfg(target_os = "android")]
struct OtMedia<R: Runtime> {
    handle: PluginHandle<R>,
}

#[cfg(target_os = "android")]
#[derive(Debug)]
struct PlugErr(String);

#[cfg(target_os = "android")]
impl std::fmt::Display for PlugErr {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str(&self.0)
    }
}

#[cfg(target_os = "android")]
impl std::error::Error for PlugErr {}

fn forward<R, T>(app: &AppHandle<R>, command: &str, payload: &T) -> Result<(), String>
where
    R: Runtime,
    T: Serialize + ?Sized,
{
    #[cfg(target_os = "android")]
    {
        app.state::<OtMedia<R>>()
            .handle
            .run_mobile_plugin::<serde_json::Value>(command, payload)
            .map(|_| ())
            .map_err(|e| e.to_string())
    }
    #[cfg(not(target_os = "android"))]
    {
        let _ = (app, command, payload);
        Ok(())
    }
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct UpdatePayload<'a> {
    title: &'a str,
    artist: &'a str,
    album: Option<&'a str>,
    artwork_url: Option<&'a str>,
    playing: bool,
    position_ms: i64,
    duration_ms: i64,
}

#[tauri::command]
async fn update<R: Runtime>(
    app: AppHandle<R>,
    title: String,
    artist: String,
    album: Option<String>,
    artwork_url: Option<String>,
    playing: bool,
    position_ms: i64,
    duration_ms: i64,
) -> Result<(), String> {
    forward(
        &app,
        "update",
        &UpdatePayload {
            title: &title,
            artist: &artist,
            album: album.as_deref(),
            artwork_url: artwork_url.as_deref(),
            playing,
            position_ms,
            duration_ms,
        },
    )
}

#[tauri::command]
async fn stop<R: Runtime>(app: AppHandle<R>) -> Result<(), String> {
    forward(&app, "stop", &serde_json::json!({}))
}

#[derive(Serialize)]
struct RegisterPayload<'a> {
    event: &'a str,
    handler: &'a Channel<serde_json::Value>,
}

#[tauri::command]
async fn register_listener<R: Runtime>(
    app: AppHandle<R>,
    event: String,
    handler: Channel<serde_json::Value>,
) -> Result<(), String> {
    forward(
        &app,
        "registerListener",
        &RegisterPayload {
            event: &event,
            handler: &handler,
        },
    )
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct RemovePayload<'a> {
    event: &'a str,
    channel_id: u64,
}

#[tauri::command]
async fn remove_listener<R: Runtime>(
    app: AppHandle<R>,
    event: String,
    channel_id: u64,
) -> Result<(), String> {
    forward(
        &app,
        "removeListener",
        &RemovePayload {
            event: &event,
            channel_id,
        },
    )
}

pub fn init<R: Runtime>() -> TauriPlugin<R> {
    tauri::plugin::Builder::new("ot-media")
        .invoke_handler(tauri::generate_handler![
            update,
            stop,
            register_listener,
            remove_listener
        ])
        .setup(|app, api| {
            #[cfg(target_os = "android")]
            {
                let handle = api
                    .register_android_plugin("io.github.yaw0110.otmedia", "MediaPlugin")
                    .map_err(|e| PlugErr(e.to_string()))?;
                app.manage(OtMedia { handle });
            }
            #[cfg(not(target_os = "android"))]
            {
                let _ = (app, api);
            }
            Ok(())
        })
        .build()
}
