import { createRouter, createWebHashHistory } from "vue-router";
import { requestAgentMode } from "../stores/ui";

const router = createRouter({
  history: createWebHashHistory(),
  routes: [
    { path: "/", redirect: "/search" },
    { path: "/search", component: () => import("../views/SearchView.vue") },
    // The chat page became Agent mode. Old links open it.
    {
      path: "/chat",
      redirect: () => {
        requestAgentMode();
        return "/search";
      },
    },
    { path: "/playlists", component: () => import("../views/PlaylistsView.vue") },
    {
      path: "/playlist",
      name: "playlist-detail",
      // Phone: the page head shows its own back button, not the drawer's menu button.
      meta: { back: true },
      component: () => import("../views/PlaylistDetailView.vue"),
    },
    { path: "/library", component: () => import("../views/LibraryView.vue") },
    { path: "/recent", component: () => import("../views/RecentView.vue") },
    { path: "/local", component: () => import("../views/LocalView.vue") },
    { path: "/toplist", component: () => import("../views/ToplistView.vue") },
    { path: "/downloads", component: () => import("../views/DownloadsView.vue") },
    { path: "/source-maps", component: () => import("../views/SourceMapsView.vue") },
    { path: "/settings", component: () => import("../views/SettingsView.vue") },
  ],
});

export default router;
