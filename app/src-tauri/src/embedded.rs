//! In-process Go backend for Android/iOS (no sidecar child process).

use crate::SidecarInfo;
use std::ffi::{CStr, CString};
use std::os::raw::c_char;

#[link(name = "opentone")]
unsafe extern "C" {
    fn OtSetPublicMusicDir(dir: *const c_char);
    fn OtStart(root_dir: *const c_char, port: i32) -> *mut c_char;
    fn OtStop();
    fn OtFreeString(s: *mut c_char);
}

pub fn start(root_dir: &str, music_dir: &str) -> Result<SidecarInfo, String> {
    if !music_dir.is_empty() {
        let c_music = CString::new(music_dir).map_err(|e| e.to_string())?;
        unsafe { OtSetPublicMusicDir(c_music.as_ptr()) };
    }
    let c_root = CString::new(root_dir).map_err(|e| e.to_string())?;
    let ptr = unsafe { OtStart(c_root.as_ptr(), 0) };
    if ptr.is_null() {
        return Err("OtStart returned null".into());
    }
    let json = unsafe {
        let s = CStr::from_ptr(ptr)
            .to_str()
            .map_err(|e| e.to_string())?
            .to_owned();
        OtFreeString(ptr);
        s
    };
    let ready: serde_json::Value =
        serde_json::from_str(&json).map_err(|e| format!("ready json: {e}: {json}"))?;
    if ready["event"].as_str() == Some("error") {
        return Err(ready["error"]
            .as_str()
            .unwrap_or("embedded backend failed")
            .to_string());
    }
    Ok(SidecarInfo {
        url: ready["url"]
            .as_str()
            .ok_or("missing url")?
            .to_string(),
        token: ready["token"]
            .as_str()
            .ok_or("missing token")?
            .to_string(),
        alive: true,
    })
}

pub fn stop() {
    unsafe { OtStop() }
}
