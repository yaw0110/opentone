//! Android system calls the shell needs: the public music directory, legacy storage, media scan.
//!
//! tao/wry initializes [`ndk_context`] from the `Application` in `Activity.onCreate`,
//! before the Rust entry point. [`android_context`] panics if that has not happened;
//! this module turns that into `Err` instead of crashing the process.
#![cfg(target_os = "android")]

use jni::objects::{JString, JValue};
use jni::{JNIEnv, JavaVM};

fn try_android_context() -> Result<ndk_context::AndroidContext, String> {
    // `android_context` is `expect` on a private static. Debug builds unwind, so
    // this becomes Err. Release sets `panic = "abort"` and cannot catch it;
    // tao initializes the context before `main`, so that path is not the normal one.
    let ctx = match std::panic::catch_unwind(ndk_context::android_context) {
        Ok(ctx) => ctx,
        Err(payload) => {
            return Err(format!(
                "ndk-context is not initialized ({}); tao/wry must call initialize_android_context before setup",
                panic_message(&payload)
            ));
        }
    };
    if ctx.vm().is_null() || ctx.context().is_null() {
        return Err(
            "ndk-context JavaVM or Context is null; tao/wry should set both from the Activity"
                .into(),
        );
    }
    Ok(ctx)
}

fn clear_pending(env: &mut JNIEnv) -> Option<String> {
    let pending = match env.exception_check() {
        Ok(pending) => pending,
        Err(e) => {
            let _ = env.exception_clear();
            return Some(format!("exception_check: {e}"));
        }
    };
    if !pending {
        return None;
    }
    let _ = env.exception_describe();
    let throwable = match env.exception_occurred() {
        Ok(throwable) => throwable,
        Err(e) => {
            let _ = env.exception_clear();
            return Some(format!("exception_occurred: {e}"));
        }
    };
    if let Err(e) = env.exception_clear() {
        return Some(format!("exception_clear: {e}"));
    }
    if throwable.as_raw().is_null() {
        return Some("pending JNI exception".into());
    }
    Some(throwable_message(env, throwable))
}

fn throwable_message(env: &mut JNIEnv, throwable: jni::objects::JThrowable) -> String {
    let value = match env.call_method(&throwable, "toString", "()Ljava/lang/String;", &[]) {
        Ok(value) => value,
        Err(e) => {
            let _ = env.exception_clear();
            return format!("JNI exception ({e})");
        }
    };
    let obj = match value.l() {
        Ok(obj) if !obj.as_raw().is_null() => obj,
        _ => {
            let _ = env.exception_clear();
            return "pending JNI exception".into();
        }
    };
    let jstring = JString::from(obj);
    let message = match env.get_string(&jstring) {
        Ok(s) => s.to_string_lossy().into_owned(),
        Err(e) => {
            let _ = env.exception_clear();
            format!("JNI exception ({e})")
        }
    };
    message
}

/// System music directory. Falls back to the well-known emulated path when JNI fails.
pub fn public_music_dir() -> String {
    match read_music_dir() {
        Ok(path) if !path.is_empty() => path,
        Ok(_) => "/storage/emulated/0/Music".into(),
        Err(e) => {
            eprintln!("[android] music dir: {e}");
            "/storage/emulated/0/Music".into()
        }
    }
}

fn read_music_dir() -> Result<String, String> {
    with_env(|env| {
        let key = env
            .new_string("Music")
            .map_err(|e| format!("new_string(Music): {e}"))?;
        let value = env
            .call_static_method(
                "android/os/Environment",
                "getExternalStoragePublicDirectory",
                "(Ljava/lang/String;)Ljava/io/File;",
                &[JValue::Object(&*key)],
            )
            .map_err(|e| format!("getExternalStoragePublicDirectory: {e}"))?;
        let file = value
            .l()
            .map_err(|e| format!("music File: {e}"))?;
        if file.as_raw().is_null() {
            return Err("music dir is null".into());
        }
        let path = env
            .call_method(&file, "getAbsolutePath", "()Ljava/lang/String;", &[])
            .map_err(|e| format!("getAbsolutePath: {e}"))?;
        let obj = path.l().map_err(|e| format!("path: {e}"))?;
        if obj.as_raw().is_null() {
            return Err("music path is null".into());
        }
        let jstring = JString::from(obj);
        let text = env
            .get_string(&jstring)
            .map_err(|e| format!("get_string: {e}"))?;
        Ok(text.to_string_lossy().into_owned())
    })
}

/// "granted" when shared storage is usable, "denied" when the user refused
/// WRITE_EXTERNAL_STORAGE on API 24–28. Newer Android does not need that permission.
pub fn request_legacy_storage() -> Result<String, String> {
    let code = with_env(|env| {
        let value = env
            .call_static_method(
                "io/github/yaw0110/opentone/MainActivity",
                "beginLegacyRequest",
                "()I",
                &[],
            )
            .map_err(|e| format!("beginLegacyRequest: {e}"))?;
        value.i().map_err(|e| format!("beginLegacyRequest result: {e}"))
    })?;
    match code {
        2 => Ok("granted".into()),
        1 => Ok("granted".into()), // asked on the UI thread; the write falls back if still denied
        _ => Ok("denied".into()),
    }
}

pub fn scan_media_file(path: &str) -> Result<(), String> {
    if path.is_empty() {
        return Ok(());
    }
    with_env(|env| {
        let jpath = env
            .new_string(path)
            .map_err(|e| format!("new_string(path): {e}"))?;
        env.call_static_method(
            "io/github/yaw0110/opentone/MainActivity",
            "scanMedia",
            "(Ljava/lang/String;)V",
            &[JValue::Object(&*jpath)],
        )
        .map_err(|e| format!("scanMedia: {e}"))?;
        Ok(())
    })
}

fn with_env<T>(f: impl FnOnce(&mut JNIEnv) -> Result<T, String>) -> Result<T, String> {
    let ctx = try_android_context()?;
    let vm = unsafe { JavaVM::from_raw(ctx.vm().cast()) }
        .map_err(|e| format!("JavaVM::from_raw: {e}"))?;
    let mut env = vm
        .attach_current_thread()
        .map_err(|e| format!("attach_current_thread: {e}"))?;
    let out = f(&mut env);
    if let Some(pending) = clear_pending(&mut env) {
        return match out {
            Ok(_) => Err(format!("pending JNI exception: {pending}")),
            Err(e) => Err(format!("{e} (uncleared: {pending})")),
        };
    }
    out
}

fn panic_message(payload: &(dyn std::any::Any + Send)) -> String {
    if let Some(s) = payload.downcast_ref::<&str>() {
        return (*s).to_string();
    }
    if let Some(s) = payload.downcast_ref::<String>() {
        return s.clone();
    }
    "panic".into()
}
