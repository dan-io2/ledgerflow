export function StatusPill({ value }: { value: string }) {
  const positive = ["completed", "MATCHED", "resolved", "healthy"].includes(value);
  const warning = ["pending", "processing", "in_review", "unavailable", "uninvestigated"].includes(value);
  return <span className={`inline-flex rounded-full border px-2.5 py-1 text-[11px] font-semibold uppercase tracking-wide ${positive ? "border-mint/30 bg-mint/10 text-mint" : warning ? "border-amber-400/30 bg-amber-400/10 text-amber-300" : "border-coral/30 bg-coral/10 text-coral"}`}>{value.replaceAll("_", " ")}</span>;
}
