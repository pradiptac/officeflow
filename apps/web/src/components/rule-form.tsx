"use client";

import { useState } from "react";
import type { dateFields } from "@/lib/retention";
import type { Period, RetentionRule } from "@/lib/types";
import { ApiForm } from "./api-form";
import styles from "./ui.module.css";
import { FormField, Hint, Input, Select, Textarea } from "./ui/field";

type Props = { rule?: RetentionRule; templates: ReturnType<typeof dateFields> };

/** Adds a retention rule or changes one. */
export function RuleForm({ rule, templates }: Props) {
  const old = rule?.period;
  const [starts, setStarts] = useState(old?.starts === "field" ? `${old.template_id} ${old.field}` : (old?.starts ?? "registered"));
  const [counts, setCounts] = useState(old?.counts_from ?? "year");
  const [amount, setAmount] = useState(old ? String(old.amount ?? "") : "");
  const [unit, setUnit] = useState<string>(old ? (old.unit ?? "") : "year");
  const [template, field] = starts.split(" ");
  const period: Period = {
    ...(field ? { starts: "field", template_id: template!, field } : { starts: starts as "registered" | "archived", template_id: null, field: null }),
    counts_from: counts,
    amount: unit === "" ? null : Number(amount),
    unit: unit === "" ? null : (unit as Period["unit"]),
  };
  const gone = field && !templates.some((t) => t.id === template && t.fields.some((f) => f.key === field));
  return (
    <ApiForm
      method={rule ? "PATCH" : "POST"}
      path={rule ? `/retention-policies/${rule.id}` : "/retention-policies"}
      fixed={{ period, ...(rule && { revision: rule.revision }) }}
      submit={rule ? "Save rule" : "Add rule"}
      done={rule ? "Saved. It counts for all documents with this rule." : "Rule added."}
      keep={rule !== undefined}
    >
      <FormField>
        Name
        <Input name="name" defaultValue={rule?.name} required maxLength={200} autoComplete="off" placeholder="Accounting records" />
      </FormField>
      <FormField>
        Description (optional)
        <Textarea name="description" data-as="text" defaultValue={rule?.description} rows={2} maxLength={1000} placeholder="Why this long, for example the law that asks for it" />
      </FormField>
      <fieldset className={styles.period}>
        <legend>Keep documents</legend>
        {unit !== "" && <Input aria-label="How many" type="number" min={1} max={{ day: 36500, month: 1200, year: 100 }[unit]} required value={amount} onChange={(event) => setAmount(event.target.value)} />}
        <Select aria-label="Unit" value={unit} onChange={(event) => setUnit(event.target.value)}>
          <option value="day">days</option>
          <option value="month">months</option>
          <option value="year">years</option>
          <option value="">forever</option>
        </Select>
      </fieldset>
      {unit !== "" && (
        <>
          <FormField>
            Counted from
            <Select value={starts} onChange={(event) => setStarts(event.target.value)}>
              <option value="registered">When the document is added</option>
              <option value="archived">When it is archived</option>
              {gone && <option value={starts}>A field that no longer exists</option>}
              {templates.map((t) => (
                <optgroup key={t.id} label={`A date in the template ${t.name}`}>
                  {t.fields.map((f) => <option key={f.key} value={`${t.id} ${f.key}`}>{f.label}</option>)}
                </optgroup>
              ))}
            </Select>
            {field && <Hint as="small">Then the rule is only for documents with this template. While the date is missing, the document is kept.</Hint>}
          </FormField>
          <FormField>
            Begins
            <Select value={counts} onChange={(event) => setCounts(event.target.value as Period["counts_from"])}>
              <option value="day">On that day</option>
              <option value="year">At the end of that year</option>
              <option value="financial_year">At the end of that financial year</option>
            </Select>
          </FormField>
        </>
      )}
    </ApiForm>
  );
}
