import { createPinia } from "pinia";
import { createApp } from "vue";
import App from "./App.vue";
import { desktopDownloadTools, setupMacTitlebar } from "./platform";
import router from "./router";
import "./styles/fonts.css";
import "./styles/tokens.css";
import "./styles/base.css";

// WebView gives env(safe-area-inset-top) and leaves the bottom inset at 0.
if (!desktopDownloadTools()) document.documentElement.dataset.android = "";

void setupMacTitlebar();

createApp(App).use(createPinia()).use(router).mount("#app");
