-keep class io.github.yaw0110.otmedia.MediaPlugin { *; }
-keep class io.github.yaw0110.otmedia.UpdateArgs { *; }
-keepclassmembers class * extends app.tauri.plugin.Plugin {
    @app.tauri.annotation.Command <methods>;
    @app.tauri.annotation.PermissionCallback <methods>;
}
