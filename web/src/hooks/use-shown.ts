import { type FetchQueryOptions, type QueryKey, useQueryClient } from "@tanstack/react-query";
import { useMemo, useState } from "react";
import { toast } from "sonner";

import type { OpenSettings } from "@/context/open-settings";

// useShown is what a page of settings shows: what lark has, or, while something
// that was typed is not saved, what lark had when the typing began. A save then
// gives back the revision that is shown, and lark refuses it when somebody else
// was faster, in place of the page writing over what they did.
//
// take shows what lark answered to a save, and what is typed elsewhere on the
// page stays. round changes when the newest is loaded over what was typed: it is
// the key of what holds that.
export function useShown<T, K extends QueryKey>(latest: T, query: FetchQueryOptions<T, Error, T, K>) {
  const queries = useQueryClient();
  // seen is what lark had when that was last taken over.
  const [{ shown, seen, round }, setState] = useState({ shown: latest, seen: latest, round: 0 });
  const [parts, setParts] = useState<readonly string[]>([]);
  const unsaved = parts.length > 0;
  if (!unsaved && seen !== latest) setState({ shown: latest, seen: latest, round });
  const open = useMemo<OpenSettings>(
    () => ({
      mark: (part, on) => setParts((was) => (was.includes(part) === on ? was : on ? [...was, part] : was.filter((p) => p !== part))),
      loadNewest: () =>
        void queries.fetchQuery({ ...query, staleTime: 0 }).then(
          (next) => {
            setParts([]);
            setState((was) => ({ ...was, shown: next, round: was.round + 1 }));
          },
          (e: Error) => toast.error(e.message),
        ),
    }),
    // A page is of one app, and has the app's ID for its key.
    [queries],
  );
  const take = (next: T) => {
    queries.setQueryData(query.queryKey, next as never);
    setState((was) => ({ ...was, shown: next }));
  };
  return { shown, round, unsaved, open, take };
}
