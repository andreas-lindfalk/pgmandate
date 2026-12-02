import { CopyButton } from "@/components/ui/copy-button";

/** A value to copy, such as a token or an audience, under its title. */
export function Snippet({ title, text }: { title: string; text: string }) {
  return (
    <div>
      <div className="mb-1.5 flex items-center justify-between gap-3">
        <p className="text-[13px] font-medium">{title}</p>
        <CopyButton text={text} label={`Copy ${title.toLowerCase()}`} />
      </div>
      <pre className="overflow-x-auto rounded-[var(--radius-control)] bg-espresso px-4 py-3 font-mono text-[12px] leading-relaxed text-cream">{text}</pre>
    </div>
  );
}
