import type { Named } from "@/lib/types";

type Props = { rules: Named[]; current: Named | null; none: string };

/** The retention rules to choose from. One that is switched off stays visible where it is in use. */
export function RuleSelect({ rules, current, none }: Props) {
  return (
    <select key={current?.id} name="policy_id" defaultValue={current?.id ?? ""}>
      <option value="">{none}</option>
      {current && !rules.some((r) => r.id === current.id) && <option value={current.id}>{current.name}</option>}
      {rules.map((r) => <option key={r.id} value={r.id}>{r.name}</option>)}
    </select>
  );
}
