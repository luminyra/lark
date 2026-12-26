import { cn } from "cn";
import { TriangleAlert } from "lucide-react";
import type { ReactNode } from "react";

import { Raw } from "@/components/raw";

// Notice says that something of an app's settings is not in use as it is
// saved, what the app's users notice of it, and what to do. problem is lark's
// own word for it.
export function Notice({ title, problem, tone = "bad", children, action }: { title: string; problem?: string; tone?: "bad" | "warn"; children: ReactNode; action?: ReactNode }) {
  return (
    <section aria-label={title} className={cn("flex gap-3 rounded-xl border px-4 py-4 text-sm sm:px-5", tone === "bad" ? "border-destructive/30 bg-destructive/5" : "border-warning/50 bg-warning/10")}>
      <TriangleAlert className={cn("mt-0.5 size-4 shrink-0", tone === "bad" ? "text-destructive" : "text-warning")} aria-hidden="true" />
      <div className="flex min-w-0 flex-1 flex-col items-start gap-2">
        <p className="text-pretty"><strong className="font-medium">{title}</strong> {children}</p>
        {problem && <Raw>{problem}</Raw>}
        {action}
      </div>
    </section>
  );
}
