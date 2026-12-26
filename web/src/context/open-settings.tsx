import { createContext, useContext, useEffect } from "react";

// OpenSettings is the page of settings that is open: its forms mark which of
// them holds something that is not saved, and an error that says that somebody
// else was faster offers to load what they saved.
export interface OpenSettings {
  mark: (part: string, unsaved: boolean) => void;
  loadNewest: () => void;
}

export const OpenSettingsContext = createContext<OpenSettings | null>(null);

// useUnsaved marks a form of the page.
export function useUnsaved(part: string, unsaved: boolean) {
  const mark = useContext(OpenSettingsContext)?.mark;
  useEffect(() => {
    mark?.(part, unsaved);
    return () => mark?.(part, false);
  }, [mark, part, unsaved]);
}
