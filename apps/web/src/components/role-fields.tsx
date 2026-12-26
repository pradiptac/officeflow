import type { Role } from "@/lib/types";
import styles from "./ui.module.css";

const names: Record<string, string> = {
  "users.manage": "Invite, disable and enable people",
  "departments.manage": "Change departments and their members",
  "groups.manage": "Change groups and their members",
  "roles.manage": "Change roles and give them to people, including every other permission",
  "documents.create": "Upload documents",
  "documents.view": "See all documents, also confidential ones",
  "documents.edit": "Edit documents and add new versions",
  "documents.manage": "Move, hand over, classify, delete and restore documents",
  "documents.share_outside": "Create links for people outside, to documents they may manage",
  "templates.manage": "Create templates and publish new versions",
  "tags.manage": "Create, change, merge and delete tags",
  "workflows.manage": "Create workflows, and look after running ones, with the titles of all their documents",
  "retention.manage": "Say how long documents are kept, and take them out of the archive",
  "legal_holds.manage": "Protect documents with legal holds, and release them. Only for the whole company",
  "documents.destroy": "Ask to destroy documents for good, and approve what others have asked for. Only for the whole company",
  "settings.manage": "Change how documents are numbered, and what links for people outside may do",
  "audit.view": "Search and export the audit log: who did what and when. Only for the whole company",
  "storage.view": "See used storage, and the names of all infected and damaged files",
};

export const permissionName = (permission: string) => names[permission] ?? permission;

export function RoleFields({ role, available }: { role?: Role; available: string[] }) {
  return (
    <>
      <label className={styles.field}>
        Name
        <input name="name" defaultValue={role?.name} required maxLength={200} autoComplete="off" />
      </label>
      <fieldset className={styles.choices}>
        <legend>People with this role can</legend>
        {available.map((p) => (
          <label key={p} className={styles.check}>
            <input type="checkbox" name="permissions[]" value={p} defaultChecked={role?.permissions.includes(p)} /> {permissionName(p)}
          </label>
        ))}
      </fieldset>
    </>
  );
}
