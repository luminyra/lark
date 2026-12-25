import { defaultStringifySearch, parseSearchWith } from "@tanstack/react-router";

// The filters of a page are in its address, where the router reads each value
// as JSON. The IDs of conversations and reports have 19 digits, more than a
// number of JavaScript holds, and would come out as others: a number that does
// not read back as it was written stays a string. Written, such a string has
// quotes, so that the page around an embedded console reads it as one too.
export function exact(value: string): unknown {
  const read: unknown = JSON.parse(value);
  return typeof read === "number" && String(read) !== value ? value : read;
}

export const parseSearch = parseSearchWith(exact);
export const stringifySearch = defaultStringifySearch;
