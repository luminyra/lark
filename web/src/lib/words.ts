// The word list of an app is text in the format of comb: a word to a line,
// lines that start with # are notes, [name] starts a section, and the words
// after [allow] are exceptions. This reads it as comb does, to count the words
// and to say which line is wrong before lark is asked.

// most is how much text lark takes, in bytes.
export const most = 1 << 20;

// Fault is what is wrong with a line. lark finds those of "empty" alone, a word
// of nothing but signs.
export type Fault = "section" | "columns" | "allow" | "empty" | "other";

export interface Words {
  words: number;
  exceptions: number;
  bytes: number;
  wrong?: { line: number; fault: Fault };
}

// lines calls f with each line, trimmed as comb trims it, until f returns
// true, and returns that line's number, or 0.
function lines(text: string, f: (line: string) => boolean | void): number {
  for (let n = 1, at = 0; at <= text.length; n++) {
    const end = text.indexOf("\n", at);
    const stop = end < 0 ? text.length : end;
    if (f(text.slice(at, stop).trim())) return n;
    at = stop + 1;
  }
  return 0;
}

export function readWords(text: string): Words {
  const out: Words = { words: 0, exceptions: 0, bytes: new TextEncoder().encode(text).length };
  let allow = false;
  let fault: Fault = "other";
  const line = lines(text, (l) => {
    if (!l || l.startsWith("#")) return false;
    if (l.startsWith("[")) {
      fault = "section";
      allow = l.slice(1, -1).trim() === "allow";
      return !l.endsWith("]");
    }
    const tabs = l.split("\t").length - 1;
    if (tabs > 1 || (allow && tabs)) {
      fault = tabs > 1 ? "columns" : "allow";
      return true;
    }
    if (allow) out.exceptions++;
    else out.words++;
    return false;
  });
  return line ? { ...out, wrong: { line, fault } } : out;
}

const faults: [RegExp, Fault][] = [[/section header/, "section"], [/more than two columns/, "columns"], [/allowed word/, "allow"]];

// faultOf reads which line lark says is wrong, as in "words: syntax error: line
// 12: section header without ]", or names by the word on it, as in "words: word
// is empty after normalization: \"...\"".
export function faultOf(detail: string, text: string): Words["wrong"] {
  const at = /\bline (\d+): (.*)/.exec(detail);
  if (at) return { line: Number(at[1]), fault: faults.find(([p]) => p.test(at[2]))?.[1] ?? "other" };
  const quoted = /empty after normalization: (".*")/s.exec(detail)?.[1];
  if (!quoted) return undefined;
  let word: string;
  try {
    word = JSON.parse(quoted);
  } catch {
    return undefined;
  }
  const line = lines(text, (l) => !l.startsWith("#") && !l.startsWith("[") && l.split("\t")[0].trim() === word);
  return line ? { line, fault: "empty" } : undefined;
}

// lineAt is where a line starts and ends in the text.
export function lineAt(text: string, line: number): [start: number, end: number] {
  let start = 0;
  for (let n = 1; n < line; n++) {
    const next = text.indexOf("\n", start);
    if (next < 0) break;
    start = next + 1;
  }
  const end = text.indexOf("\n", start);
  return [start, end < 0 ? text.length : end];
}
