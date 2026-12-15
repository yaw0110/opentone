use std::env;
use std::path::PathBuf;

/// Matches `scripts/build-sidecar.sh` / Tauri `externalBin` naming.
fn sidecar_bin_name(target_triple: &str) -> String {
    if target_triple.contains("pc-windows") {
        format!("opentone-sidecar-{target_triple}.exe")
    } else {
        format!("opentone-sidecar-{target_triple}")
    }
}

fn main() {
    tauri_build::build();

    let manifest = PathBuf::from(env::var("CARGO_MANIFEST_DIR").unwrap());
    let target_os = env::var("CARGO_CFG_TARGET_OS").unwrap_or_default();

    if target_os != "android" && target_os != "ios" {
        if let Ok(target) = env::var("TARGET") {
            let path = manifest.join("binaries").join(sidecar_bin_name(&target));
            println!("cargo:rerun-if-changed={}", path.display());
            if !path.exists() {
                println!(
                    "cargo:warning=missing sidecar {}; run ./scripts/build-sidecar.sh or npm run prepare:sidecar",
                    path.display()
                );
            }
        }
        return;
    }
    let libs = manifest.join("mobile-libs");

    if target_os == "android" {
        let abi = match env::var("CARGO_CFG_TARGET_ARCH").unwrap_or_default().as_str() {
            "aarch64" => "arm64-v8a",
            "arm" => "armeabi-v7a",
            "x86_64" => "x86_64",
            other => {
                println!("cargo:warning=unknown android arch {other}; skip libopentone link");
                return;
            }
        };
        let dir = libs.join("android").join(abi);
        if !dir.join("libopentone.so").exists() {
            println!(
                "cargo:warning=missing {}; run scripts/build-mobile-lib.sh android",
                dir.join("libopentone.so").display()
            );
            return;
        }
        println!("cargo:rustc-link-search=native={}", dir.display());
        println!("cargo:rustc-link-lib=dylib=opentone");
        println!("cargo:rerun-if-changed={}", dir.join("libopentone.so").display());
        return;
    }

    // iOS / host smoke against mobile-libs/libopentone.*
    if libs.join("libopentone.a").exists() {
        println!("cargo:rustc-link-search=native={}", libs.display());
        println!("cargo:rustc-link-lib=static=opentone");
    }
}
