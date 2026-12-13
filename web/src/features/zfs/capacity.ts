import { useI18n } from "vue-i18n";
export function useCapacity() {
  const { t, locale } = useI18n();
  return function capacity(n?: number) {
    if (n === undefined) return t("unknown");
    const units = ["B", "KiB", "MiB", "GiB", "TiB", "PiB"];
    let i = 0;
    while (n >= 1024 && i < units.length - 1) {
      n /= 1024;
      i++;
    }
    return (
      n.toLocaleString(locale.value, { maximumFractionDigits: 2 }) +
      " " +
      units[i]
    );
  };
}
