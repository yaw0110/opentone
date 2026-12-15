use crate::{SidecarInfo, SidecarState};
use std::io::{BufRead, BufReader};
use std::process::{Child, Command as StdCommand, Stdio};
use std::sync::atomic::Ordering;
use tauri::{AppHandle, Emitter, Manager};
use tauri_plugin_shell::process::{CommandChild, CommandEvent};
use tauri_plugin_shell::ShellExt;

pub enum ChildHandle {
    Shell(CommandChild),
    Std(Child),
}

fn sidecar_path_candidates() -> Vec<std::path::PathBuf> {
    let mut out = Vec::new();
    if let Ok(exe) = std::env::current_exe() {
        if let Some(dir) = exe.parent() {
            out.push(dir.join("opentone-sidecar"));
            #[cfg(windows)]
            out.push(dir.join("opentone-sidecar.exe"));
        }
    }
    let triple = if cfg!(all(target_os = "macos", target_arch = "aarch64")) {
        "aarch64-apple-darwin"
    } else if cfg!(all(target_os = "macos", target_arch = "x86_64")) {
        "x86_64-apple-darwin"
    } else if cfg!(all(target_os = "linux", target_arch = "aarch64")) {
        "aarch64-unknown-linux-gnu"
    } else if cfg!(all(target_os = "linux", target_arch = "x86_64")) {
        "x86_64-unknown-linux-gnu"
    } else if cfg!(all(target_os = "windows", target_arch = "x86_64")) {
        "x86_64-pc-windows-msvc"
    } else if cfg!(all(target_os = "windows", target_arch = "aarch64")) {
        "aarch64-pc-windows-msvc"
    } else {
        "unknown"
    };
    let name = if cfg!(windows) {
        format!("opentone-sidecar-{triple}.exe")
    } else {
        format!("opentone-sidecar-{triple}")
    };
    out.push(
        std::path::PathBuf::from(env!("CARGO_MANIFEST_DIR"))
            .join("binaries")
            .join(name),
    );
    out
}

fn spawn_via_std() -> Result<(SidecarInfo, Child), String> {
    let bin = sidecar_path_candidates()
        .into_iter()
        .find(|p| p.exists())
        .ok_or_else(|| {
            format!(
                "sidecar binary not found; tried {:?}",
                sidecar_path_candidates()
            )
        })?;
    let mut child = StdCommand::new(&bin)
        .args(["--port", "0"])
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .spawn()
        .map_err(|e| format!("spawn {}: {e}", bin.display()))?;

    let stdout = child.stdout.take().ok_or("no stdout")?;
    let stderr = child.stderr.take().ok_or("no stderr")?;
    std::thread::spawn(move || {
        for line in BufReader::new(stderr).lines().flatten() {
            eprintln!("[sidecar] {line}");
        }
    });

    let mut reader = BufReader::new(stdout);
    let mut first = String::new();
    reader
        .read_line(&mut first)
        .map_err(|e| format!("read ready: {e}"))?;
    std::thread::spawn(move || {
        for line in reader.lines().flatten() {
            eprintln!("[sidecar:out] {line}");
        }
    });

    let info = parse_ready(&first)?;
    Ok((info, child))
}

fn parse_ready(first: &str) -> Result<SidecarInfo, String> {
    let ready: serde_json::Value =
        serde_json::from_str(first.trim()).map_err(|e| format!("ready json: {e}: {first}"))?;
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

fn spawn_via_shell(app: &AppHandle) -> Result<(SidecarInfo, CommandChild), String> {
    let names = ["binaries/opentone-sidecar", "opentone-sidecar"];
    let mut last_err = String::from("no sidecar name worked");
    for name in names {
        let cmd = match app.shell().sidecar(name) {
            Ok(c) => c.args(["--port", "0"]),
            Err(e) => {
                last_err = format!("{name}: {e}");
                continue;
            }
        };
        match cmd.spawn() {
            Ok((mut rx, child)) => {
                let (tx, rx_ready) = std::sync::mpsc::channel::<Result<String, String>>();
                tauri::async_runtime::spawn(async move {
                    let mut sent = false;
                    while let Some(event) = rx.recv().await {
                        match event {
                            CommandEvent::Stdout(line) => {
                                let text = String::from_utf8_lossy(&line).trim().to_string();
                                if text.is_empty() {
                                    continue;
                                }
                                if !sent {
                                    sent = true;
                                    let _ = tx.send(Ok(text));
                                } else {
                                    eprintln!("[sidecar:out] {text}");
                                }
                            }
                            CommandEvent::Stderr(line) => {
                                let text = String::from_utf8_lossy(&line).trim().to_string();
                                if !text.is_empty() {
                                    eprintln!("[sidecar] {text}");
                                }
                            }
                            CommandEvent::Error(err) => {
                                if !sent {
                                    let _ = tx.send(Err(err));
                                }
                            }
                            CommandEvent::Terminated(_) => break,
                            _ => {}
                        }
                    }
                });
                let first = rx_ready
                    .recv_timeout(std::time::Duration::from_secs(20))
                    .map_err(|_| "sidecar ready timeout".to_string())??;
                let info = parse_ready(&first)?;
                return Ok((info, child));
            }
            Err(e) => {
                last_err = format!("{name} spawn: {e}");
            }
        }
    }
    Err(last_err)
}

pub fn spawn_sidecar(app: &AppHandle, state: &SidecarState) -> Result<SidecarInfo, String> {
    match spawn_via_shell(app) {
        Ok((info, child)) => {
            *state.info.lock().unwrap() = Some(info.clone());
            *state.child.lock().unwrap() = Some(ChildHandle::Shell(child));
            Ok(info)
        }
        Err(shell_err) => {
            eprintln!("[sidecar] shell spawn failed ({shell_err}); falling back to std::process");
            let (info, child) = spawn_via_std()?;
            *state.info.lock().unwrap() = Some(info.clone());
            *state.child.lock().unwrap() = Some(ChildHandle::Std(child));
            Ok(info)
        }
    }
}

pub fn kill_sidecar(state: &SidecarState) {
    state.restart_used.store(true, Ordering::SeqCst);
    match state.child.lock().unwrap().take() {
        Some(ChildHandle::Shell(c)) => {
            let _ = c.kill();
        }
        Some(ChildHandle::Std(mut c)) => {
            let _ = c.kill();
            let _ = c.wait();
        }
        None => {}
    }
    if let Some(info) = state.info.lock().unwrap().as_mut() {
        info.alive = false;
    }
}

pub fn watch_child(app: AppHandle) {
    std::thread::spawn(move || loop {
        std::thread::sleep(std::time::Duration::from_millis(1000));
        let Some(state) = app.try_state::<SidecarState>() else {
            break;
        };
        let exited = {
            let mut guard = state.child.lock().unwrap();
            match guard.as_mut() {
                Some(ChildHandle::Std(child)) => match child.try_wait() {
                    Ok(Some(status)) => {
                        *guard = None;
                        Some(status.to_string())
                    }
                    _ => None,
                },
                Some(ChildHandle::Shell(_)) | None => {
                    let info = state.info.lock().unwrap().clone();
                    if let Some(info) = info {
                        if info.alive {
                            if let Some(addr) =
                                info.url.strip_prefix("http://").and_then(|s| s.parse().ok())
                            {
                                if std::net::TcpStream::connect_timeout(
                                    &addr,
                                    std::time::Duration::from_millis(200),
                                )
                                .is_err()
                                {
                                    *guard = None;
                                    Some("healthcheck failed".into())
                                } else {
                                    None
                                }
                            } else {
                                None
                            }
                        } else {
                            None
                        }
                    } else {
                        None
                    }
                }
            }
        };
        if let Some(reason) = exited {
            eprintln!("[sidecar] exited: {reason}");
            if let Some(info) = state.info.lock().unwrap().as_mut() {
                info.alive = false;
            }
            if !state.restart_used.swap(true, Ordering::SeqCst) {
                match spawn_sidecar(&app, &state) {
                    Ok(info) => {
                        let _ = app.emit("sidecar://restarted", &info);
                    }
                    Err(e) => {
                        let _ = app.emit("sidecar://error", e.clone());
                        let _ = app.emit("sidecar://exited", e);
                    }
                }
            } else {
                let _ = app.emit("sidecar://exited", reason);
            }
        }
    });
}
