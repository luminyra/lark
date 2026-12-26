import { Button } from "@luminyra/console/ui/button";
import { FileUp } from "lucide-react";
import { useRef } from "react";
import { useTranslation } from "react-i18next";
import { toast } from "sonner";

// FileButton reads a text file into a field. It stays in the browser until the
// field is saved. most is how large the file may be, in bytes.
export function FileButton({ accept, most, label, onText }: { accept: string; most: number; label: string; onText: (text: string) => void }) {
  const { t } = useTranslation();
  const input = useRef<HTMLInputElement>(null);
  return (
    <>
      <input
        ref={input}
        type="file"
        accept={accept}
        aria-label={label}
        tabIndex={-1}
        className="hidden"
        onChange={async (e) => {
          const file = e.target.files?.[0];
          // The same file can be picked again after it was changed.
          e.target.value = "";
          if (!file) return;
          if (file.size > most) return void toast.error(t("settings.fileTooLarge"));
          try {
            onText(new TextDecoder("utf-8", { fatal: true }).decode(await file.arrayBuffer()));
          } catch {
            toast.error(t("settings.fileUnreadable"));
          }
        }}
      />
      <Button type="button" size="sm" variant="outline" onClick={() => input.current?.click()}>
        <FileUp />
        {label}
      </Button>
    </>
  );
}
