import assert from "node:assert/strict";
import { test } from "node:test";

import { faultOf, lineAt, most, readWords } from "./words.ts";

test("words, exceptions and size are counted as comb reads them", () => {
  assert.deepEqual(readWords("# note\n[ads]\n 加微信 \nspam\tfraud\n\n[allow]\nspam box\n[]\nmore"), { words: 3, exceptions: 1, bytes: 61 });
  assert.deepEqual(readWords(""), { words: 0, exceptions: 0, bytes: 0 });
  assert.equal(readWords("a\r\nb\r\n").words, 2);
});

test("the first line that cannot be read is named", () => {
  assert.deepEqual(readWords("a\n[ads\nb").wrong, { line: 2, fault: "section" });
  assert.deepEqual(readWords("a\tb\tc").wrong, { line: 1, fault: "columns" });
  assert.deepEqual(readWords("[allow]\na\tb").wrong, { line: 2, fault: "allow" });
});

test("what lark says is led back to its line", () => {
  assert.deepEqual(faultOf("words: syntax error: line 12: section header without ]", ""), { line: 12, fault: "section" });
  assert.deepEqual(faultOf("words: syntax error: line 3: invalid UTF-8", ""), { line: 3, fault: "other" });
  assert.deepEqual(faultOf('words: word is empty after normalization: "..."', "a\n# ...\n ...\tads\n"), { line: 3, fault: "empty" });
  assert.deepEqual(faultOf('words: word is empty after normalization: "\\"!\\""', 'a\n"!"'), { line: 2, fault: "empty" });
  assert.equal(faultOf('words: word is empty after normalization: "\\x01"', "a"), undefined);
  assert.equal(faultOf("words: must have a word when the filter is on", "a"), undefined);
});

test("a line is found in the text", () => {
  assert.deepEqual([1, 2, 3].map((n) => lineAt("ab\n\ncde", n)), [[0, 2], [3, 3], [4, 7]]);
});

test("a list of 1 MiB is read in the time between two keys", () => {
  const text = "敏感词\n".repeat(most / 10);
  const start = performance.now();
  assert.equal(readWords(text).words, Math.floor(most / 10));
  assert.ok(performance.now() - start < 500);
});
