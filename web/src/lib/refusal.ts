// lark says in English which field it does not take, as in "app_id: is of no
// app that ward has". Refusals that an operator can bring about have a key of
// the locales' refusals; the others are only said to be wrong, with lark's own
// words beneath.

const known: [RegExp, string][] = [
  [/^app_id: .*operators sign in to/, "consoleApp"],
  [/^app_id: is of no app/, "noApp"],
  [/^app_id: must be/, "appId"],
  [/^key: must be one of/, "wardKeyForm"],
  [/^key: is not one that ward takes/, "wardKeyOther"],
  [/^name: is of one too many/, "keysMany"],
  [/^name: must be/, "keyName"],
  [/^words: must have a word/, "noWords"],
  [/^words: must be text/, "tooLong"],
  [/^[\w.]+\.key: must be the PEM/, "p8"],
  [/^fcm\.credentials: /, "account"],
  [/^fcm\.project_id: /, "project"],
  [/^[\w.]+: The stored secrets cannot be opened/, "sealed"],
  [/^[\w.]+: Enter this secret again/, "again"],
  [/^[\w.]+: is an address in an internal network/, "internal"],
];

export interface Refusal {
  field: string;
  key: string;
}

// refusalOf is the field that lark refused and the key of why, "other" for a
// reason that the console does not know, or null for another error.
export function refusalOf(error: unknown): Refusal | null {
  const { reason, detail } = (error ?? {}) as { reason?: string; detail?: string };
  if (reason !== "LARK_INVALID_ARGUMENT" && reason !== "LARK_INTERNAL_ADDRESS") return null;
  const field = /^([a-z][a-z0-9_.]*): /.exec(detail ?? "")?.[1];
  return field ? { field, key: known.find(([p]) => p.test(detail!))?.[1] ?? "other" } : null;
}
