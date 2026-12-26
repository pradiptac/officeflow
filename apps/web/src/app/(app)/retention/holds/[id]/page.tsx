import type { Metadata } from "next";
import { redirect } from "next/navigation";
import { ApiButton, ApiForm } from "@/components/api-form";
import { KeptDocuments } from "@/components/kept-documents";
import { LocalDate } from "@/components/local-date";
import { Back, Facts, Intro, prose } from "@/components/ui/text";
import { Section } from "@/components/ui/section";
import { FormField, Textarea } from "@/components/ui/field";
import { load } from "@/lib/api";
import { signedIn } from "@/lib/me";
import { documentCount } from "@/lib/retention";
import type { Document, LegalHold, Page } from "@/lib/types";

export const metadata: Metadata = { title: "Legal hold" };

type Props = { params: Promise<{ id: string }>; searchParams: Promise<{ cursor?: string | string[] }> };

export default async function Hold({ params, searchParams }: Props) {
  const [{ may }, { id: raw }, { cursor: from = "" }] = await Promise.all([signedIn(), params, searchParams]);
  if (!may("legal_holds.manage")) {
    redirect("/retention");
  }
  const [id, cursor] = [encodeURIComponent(raw), String(from)];
  const hold = await load<LegalHold>(`/legal-holds/${id}`);
  const found = await load<Page<"documents", Document>>(`/documents?${new URLSearchParams({ hold: id, cursor })}`);
  return (
    <>
      <Back href={`/retention?show=${hold.released_at ? "released" : "holds"}`}>{hold.released_at ? "Released holds" : "All legal holds"}</Back>
      <h1>{hold.name}</h1>
      <p className={prose}>{hold.reason}</p>
      <Facts>
        <div><dt>Began</dt><dd><LocalDate value={hold.created_at} />, {hold.created_by}</dd></div>
        {hold.released_at && <div><dt>Released</dt><dd><LocalDate value={hold.released_at} />, {hold.released_by}</dd></div>}
        {hold.released_at && <div><dt>Reason</dt><dd>{hold.release_reason}</dd></div>}
      </Facts>

      <Section title={hold.documents === 0 ? "Documents" : `${documentCount(hold.documents)} ${hold.released_at ? "until then" : "under this hold"}`}>
        {!hold.released_at && <Intro className="mb-4">To add one, open the document and choose this hold under Archive and retention.</Intro>}
        <KeptDocuments
          page={`/retention/holds/${id}`}
          found={found}
          total={hold.documents}
          cursor={cursor}
          extra={hold.released_at ? undefined : (d) => (
            <ApiButton method="DELETE" path={`/documents/${d.id}/legal-holds/${id}`} label="Take out" about={d.title} question={`Take ${d.title} out of this hold?`} detail="This hold does not protect it any more. It goes on for the other documents." />
          )}
        />
      </Section>

      {!hold.released_at && (
        <Section title="Release">
          <Intro className="mb-4">The hold ends for all its documents and cannot begin again. A document that is also under another hold stays protected.</Intro>
          <ApiForm method="POST" path={`/legal-holds/${id}/release`} submit="Release legal hold" done="Released.">
            <FormField>
              Why does it end?
              <Textarea name="reason" data-as="text" required rows={3} maxLength={2000} />
            </FormField>
          </ApiForm>
        </Section>
      )}
    </>
  );
}
