import type { Department, Document } from "./types";

export const classifications: Record<Document["classification"], string> = {
  internal: "Everyone in the department",
  confidential: "Confidential",
};

/** Whether the person may add documents anywhere. The API checks it again. */
export const mayUpload = (may: (permission: string) => boolean, departments: Department[]) => may("documents.create") || departments.some((d) => d.can_create);

/** The address of a list of documents. */
export function listPath(filter: { place?: string; q?: string; template?: string; tag?: string; cursor?: string }): string {
  const query = new URLSearchParams(Object.entries(filter).filter(([, value]) => value));
  return query.size > 0 ? `/documents?${query}` : "/documents";
}

/** Larger files are only loaded when somebody wants them. */
export const previewLimit = 50 * 1024 ** 2;
