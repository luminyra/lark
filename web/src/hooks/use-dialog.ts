import { useState } from "react";

// useDialog holds which of a page's dialogs is open and what it is of. key is
// new each time one opens, so that a form starts empty; what stays while the
// dialog closes, for it to fade out as it was.
export function useDialog<T>() {
  const [state, setState] = useState<{ what: T | null; open: boolean; key: number }>({ what: null, open: false, key: 0 });
  return {
    ...state,
    show: (what: T) => setState((was) => ({ what, open: true, key: was.key + 1 })),
    onOpenChange: (open: boolean) => setState((was) => ({ ...was, open })),
  };
}
