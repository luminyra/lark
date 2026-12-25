import assert from "node:assert/strict";
import { test } from "node:test";

import { parseSearch, stringifySearch } from "./search.ts";

const id = "7340032845123456789";
const read = (address: string) => parseSearch(address) as Record<string, unknown>;

test("an ID in an address stays as it is, typed or written by the console", () => {
  assert.equal(read(`?group=${id}`).group, id);
  assert.equal(read(stringifySearch({ group: id })).group, id);
  assert.equal(stringifySearch(parseSearch(stringifySearch({ group: id }))), stringifySearch({ group: id }));
  // A router that reads JSON as usual, such as that of the page around it,
  // does not round it either.
  assert.equal(JSON.parse(new URLSearchParams(stringifySearch({ group: id })).get("group")!), id);
});

test("other values are read as usual", () => {
  assert.deepEqual({ ...parseSearch("?kind=spam&on=true&n=12") }, { kind: "spam", on: true, n: 12 });
});
