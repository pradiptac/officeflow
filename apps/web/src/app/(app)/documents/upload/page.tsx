import type { Metadata } from "next";
import { OpenUploads } from "@/components/open-uploads";
import { UploadForm } from "@/components/uploads";
import { Back, Intro } from "@/components/ui/text";
import { load } from "@/lib/api";
import { mayUpload } from "@/lib/documents";
import { signedIn } from "@/lib/me";
import { loadPlaces } from "@/lib/places";
import { inTreeOrder } from "@/lib/tree";
import type { Department, Template } from "@/lib/types";

export const metadata: Metadata = { title: "Upload documents" };

export default async function UploadPage({ searchParams }: { searchParams: Promise<{ department?: string | string[]; folder?: string | string[] }> }) {
  const [{ may }, { departments }, { templates }, params] = await Promise.all([
    signedIn(),
    load<{ departments: Department[] }>("/departments"),
    load<{ templates: Template[] }>("/document-templates"),
    searchParams,
  ]);
  const places = inTreeOrder(departments).filter((d) => d.can_create);
  const selected = places.find((d) => d.id === params.department)?.id ?? "";
  const all = templates.length > 0 ? await loadPlaces() : { departments: [], groups: [] };
  return (
    <>
      <Back href="/documents">All documents</Back>
      <h1>Upload documents</h1>
      {mayUpload(may, departments) ? (
        <>
          <Intro>Every file becomes a document with its own number. It is checked for malware first.</Intro>
          <UploadForm places={all} templates={templates} departments={places.map(({ id, path }) => ({ id, path }))} selected={selected} folder={selected === (params.department ?? "") ? String(params.folder ?? "") : ""} />
        </>
      ) : (
        <Intro>You do not have permission to upload documents. Ask an administrator if you need it.</Intro>
      )}
      <OpenUploads />
    </>
  );
}
