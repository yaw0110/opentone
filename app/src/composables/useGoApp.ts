import { useRouter, type RouteLocationRaw } from "vue-router";
import { useUiStore } from "../stores/ui";

/** Leave Agent mode for a page of App mode (待映射, 下载, 设置…). */
export function useGoApp() {
  const router = useRouter();
  const ui = useUiStore();
  return (to: RouteLocationRaw) => {
    ui.setMode("app");
    void router.push(to);
  };
}
