import { ref } from "vue";

export interface ConfirmReq {
  message: string;
  confirm: string;
  cancel: string;
  choose: (ok: boolean) => void;
}

export const confirmRequest = ref<ConfirmReq | null>(null);

/** In-app confirm. Resolves false on cancel or when `ms` elapses. */
export function askConfirm(
  message: string,
  labels: { confirm: string; cancel: string },
  ms: number,
): Promise<boolean> {
  confirmRequest.value?.choose(false);
  return new Promise((resolve) => {
    let done = false;
    const finish = (ok: boolean) => {
      if (done) return;
      done = true;
      clearTimeout(timer);
      if (confirmRequest.value?.choose === finish) confirmRequest.value = null;
      resolve(ok);
    };
    const timer = setTimeout(() => finish(false), ms);
    confirmRequest.value = {
      message,
      confirm: labels.confirm,
      cancel: labels.cancel,
      choose: finish,
    };
  });
}
