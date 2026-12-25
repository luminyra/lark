// problem reads an error of lark: problem details, with the reason in their
// type or in an ErrorInfo of their details.
export function problem(text: string): { message: string; reason: string } {
  try {
    const v = JSON.parse(text);
    const reasons = [v?.type, ...(Array.isArray(v?.details) ? v.details.map((d: { reason?: unknown }) => d?.reason) : [])];
    const reason = reasons.map((r) => /LARK_[A-Z_]+$/.exec(String(r ?? ""))?.[0]).find(Boolean) ?? "";
    return { message: String(v?.detail || v?.title || v?.message || text), reason };
  } catch {
    return { message: text.trim(), reason: "" };
  }
}
