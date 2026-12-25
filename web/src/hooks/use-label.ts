import { useTranslation } from "react-i18next";

// useLabel names one of lark's own words, such as an action, in the console's
// language: label("audit.actions", "report_open"). A word the console does not
// know, as from a newer lark, is shown as it is.
export function useLabel(): (group: string, word: string | undefined) => string {
  const { t, i18n } = useTranslation();
  return (group, word) => {
    if (!word) return "—";
    const key = `${group}.${word}`;
    return i18n.exists(key) ? t(key as "common.cancel") : word;
  };
}

// useKind names a kind of report. An app may have kinds of its own, which show
// as its configuration calls them.
export function useKind(): (kind: string) => string {
  const label = useLabel();
  return (kind) => label("reports.kinds", kind);
}
