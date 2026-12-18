import { inject, ref, type InjectionKey, type Ref } from "vue";
import type { paths } from "../../openapi";

export type PackageState =
  paths["/api/packages"]["get"]["responses"][200]["content"]["application/json"]["data"];

// 断流清除查询和表单，只保留恢复后是否需要回查的标记。
export const trackingInstallation: InjectionKey<Ref<boolean>> = Symbol();
export function useInstallationTracking() {
  const tracking = inject(trackingInstallation, ref(false));
  return (state: PackageState) => {
    tracking.value = !!(
      (state.upgrade?.feature && state.upgrade.code === "running") ||
      (state.request.action === "upgrade" &&
        state.request.names?.length &&
        state.status === "running")
    );
  };
}
