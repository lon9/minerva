// Resource ids are UUIDs; wrapping them at the hyphens makes a narrow table
// stack one id over four lines. Keep them on one line and let the table's
// horizontal scroll absorb the width instead.
export function IdCell({ id }: { id: string }) {
  return <span className="whitespace-nowrap font-mono text-xs">{id}</span>;
}
