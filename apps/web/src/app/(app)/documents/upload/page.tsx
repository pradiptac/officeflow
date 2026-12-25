import type { Metadata } from "next";
import Link from "next/link";
import { OpenUploads } from "@/components/open-uploads";
import { UploadForm } from "@/components/uploads";
import styles from "@/components/ui.module.css";
import { load } from "@/lib/api";
import { mayUpload } from "@/lib/documents";
import { signedIn } from "@/lib/me";
import { inTreeOrder } from "@/lib/tree";
import type { Department } from "@/lib/types";

export const metadata: Metadata = { title: "Upload documents" };

export default async function UploadPage({ searchParams }: { searchParams: Promise<{ department?: string | string[] }> }) {
  const [{ may }, { departments }, params] = await Promise.all([signedIn(), load<{ departments: Department[] }>("/departments"), searchParams]);
  const places = inTreeOrder(departments).filter((d) => d.can_create);
  return (
    <>
      <Link href="/documents" className={styles.back}>All documents</Link>
      <h1>Upload documents</h1>
      {mayUpload(may, departments) ? (
        <>
          <p className={styles.intro}>Every file becomes a document with its own number. It is checked for malware first.</p>
          <UploadForm departments={places.map(({ id, path }) => ({ id, path }))} selected={places.find((d) => d.id === params.department)?.id ?? ""} />
        </>
      ) : (
        <p className={styles.intro}>You do not have permission to upload documents. Ask an administrator if you need it.</p>
      )}
      <OpenUploads />
    </>
  );
}
